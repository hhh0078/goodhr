"""文件作用：自动发现并隔离验收本次镜像的新迁移，逐字段保护旧数据并验证完整旧应用回退。"""

import copy
from decimal import Decimal
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import uuid

from release_activate import save_json
from release_cutover import CutoverError, require
from release_rehearse import Rehearsal, assert_preserved, command, main, migration_fingerprint
from release_rehearse_platforms import in_window, keyed_rows
from release_rehearse_screening import ScreeningRehearsal
from release_retention import digest_file


POLICY = json.loads(Path(__file__).with_name("auto-release-policy.json").read_text())
APPROVED = POLICY["bootstrap_migrations"]
LIBRARY = "system.auto_reply_library"
FACT_RETIREMENT = "0126_retire_system_stat_facts.sql"
FACT_TABLE = "public.system_stat_facts"
RUNTIME_RETIREMENT = "0136_retire_runtime_logs.sql"
RUNTIME_SHA256 = "eb283111e6e0d6c9a77c10a8a471f21215e27e54ddba9db860e80c8f36e8252a"
RUNTIME_ROLLBACK = "26a2d5b028796e68efd45bbffeb2bde90881209a"
RUNTIME_TABLES = ("public.position_logs", "public.browser_events")
RUNTIME_SCOPE = "all_business_data_except_explicitly_retired_runtime_logs"
AI_URL_MIGRATION = "0127_builtin_ai_transit_url.sql"
AI_URL_MIGRATION_SHA256 = "89484d91af193f0da282c60c59ec0ca4935e50547a723e8bd0d1cd5390db26d8"
AI_URL = "https://goodhr.transit.ai.58it.cn/api/ai-compatible/v1/chat/completions"
OLD_AI_URLS = {"https://" + host + "/api/ai-compatible/v1/chat/completions"
               for host in ("goodhr.58it.cn", "goodhr5.58it.cn", "goodhr.ai.58it.cn")}
AI_MAIN_URL_MIGRATION = "0128_restore_builtin_ai_main_url.sql"
AI_MAIN_URL_MIGRATION_SHA256 = "ee2cfc31afb6fa464ce8b907edd7a29e00388668c167466b179738b94f85edc4"
AI_MAIN_URL = "https://goodhr.58it.cn/api/ai-compatible/v1/chat/completions"
AI_URL_RULES = {
    AI_URL_MIGRATION: (AI_URL_MIGRATION_SHA256, OLD_AI_URLS, AI_URL),
    AI_MAIN_URL_MIGRATION: (AI_MAIN_URL_MIGRATION_SHA256, {AI_URL}, AI_MAIN_URL),
}


TIME_CONFIG_MIGRATIONS = {
    "0145_ai_time_default_balance.sql": "43c8af2c586cff0e48b5f5a9088b3528ca01354b7c4d5af683f54e112112125b",
    "0137_daily_greeting_quota.sql": "c8c0bdf5ec324f8b7e8a9bce5002d68981b68c1cf888ccc2ff7ef1d289819ce9",
    "0129_ai_time_packages.sql": "c8763619efe9a5567b9cfa0974af57a2388c97b2aa2bff3581c2189e08ab5cea",
    "0130_zero_registration_trial.sql": "d877dfb0905bea1f535eb5c75fd89e5034c4c294e923776c943c5d9e36783858",
    "0131_ai_time_package_prices.sql": "90beefec595929f40d71f84bc5c950bcc01a2e684db84925b925d1c7a9781a5a",
}


def verify_time_config_upgrade(before, after, migrations, start, end):
    """逐行核对套餐初始化、注册赠送归零及新订单的价格和额度调整，保留旧权益和其他配置。"""
    old = keyed_rows(before, "config_key") if before else {}
    new = keyed_rows(after, "config_key") if after else {}
    seed = "0129_ai_time_packages.sql" in migrations
    trial = "0130_zero_registration_trial.sql" in migrations
    pricing = "0131_ai_time_package_prices.sql" in migrations
    allowance = "0145_ai_time_default_balance.sql" in migrations
    greeting = "0137_daily_greeting_quota.sql" in migrations
    prices = {"monthly": 6900, "quarterly": 17900, "yearly": 54900}
    additions = {"system.ai_time_plans"} if seed and "system.ai_time_plans" not in old else set()
    require(set(new) == set(old) | additions, "套餐迁移增删了未经批准的配置行")
    for key, row in old.items():
        expected = copy.deepcopy(row)
        if greeting and key == "system.app_config" and isinstance(row.get("config_value"), dict):
            value = row["config_value"]
            if "free_daily_greet_limit" not in value or str(value["free_daily_greet_limit"]) == "100":
                expected["config_value"]["free_daily_greet_limit"] = 50
        if trial and key == "system.onboarding_config" and isinstance(row.get("config_value"), dict):
            expected["config_value"]["trial_days"] = 0
        if pricing and key == "system.ai_time_plans" and isinstance(row.get("config_value"), list):
            for plan in expected["config_value"]:
                if isinstance(plan, dict) and plan.get("id") in prices:
                    plan["price_cents"] = prices[plan["id"]]
        if allowance and key == "system.ai_time_plans" and isinstance(row.get("config_value"), list):
            for plan in expected["config_value"]:
                if (isinstance(plan, dict) and plan.get("id") in ("2day", "monthly", "quarterly", "yearly")
                        and plan.get("balance_cents") == 99900):
                    plan["balance_cents"] = 999900
        require(same_ai_config_value(new[key], expected), "套餐迁移改变了其他配置字段或原更新时间")
    if additions:
        from decimal import ROUND_HALF_UP
        legacy = old.get("system.subscription_plans", {}).get("config_value", [])
        require(isinstance(legacy, list), "历史套餐格式异常，不能猜测新价格")
        def price(member, fallback):
            """严格复现SQL中的历史套餐实付分数值计算。"""
            selected = next((p for p in legacy if p.get("member_type") == member), None)
            if selected is None:
                return fallback
            value = max(Decimal(0), Decimal(str(selected["original_price"])) - Decimal(str(selected.get("discount_amount") or 0)))
            return int((value * 100).quantize(Decimal(1), rounding=ROUND_HALF_UP))
        monthly, yearly = price("plus", 4000), price("max", 34000)
        expected = [{"id": key, "name": name, "duration_days": days, "price_cents": amount,
                     "balance_cents": 999900 if allowance else 99900, "enabled": True}
                    for key, name, days, amount in (("monthly", "包月套餐", 30, monthly),
                                                   ("quarterly", "季度套餐", 90, monthly * 3),
                                                   ("yearly", "包年套餐", 365, yearly))]
        if pricing:
            for plan in expected:
                plan["price_cents"] = prices[plan["id"]]
        row = new["system.ai_time_plans"]
        require(same_ai_config_value(row.get("config_value"), expected) and row.get("enabled") is True
                and row.get("description") == "AI时间套餐：价格、天数和独立可用额度（金额单位分）",
                "新增时间套餐价格或额度与固定迁移不一致")
        require(set(row) == {"id", "config_key", "config_value", "description", "enabled", "created_at", "updated_at"}
                and re.fullmatch(r"[0-9a-fA-F-]{36}", str(row.get("id", ""))),
                "新增套餐行的标识或字段异常")
        in_window(row["created_at"], start, end)
        in_window(row["updated_at"], start, end)
    return {"migrations": {name: TIME_CONFIG_MIGRATIONS[name] for name in migrations},
            "exact_config_changes_verified": True, "legacy_member_and_wallet_data_preserved": True,
            "allowed_data_changes": (["system.app_config.free_daily_greet_limit缺省值改为50"] if greeting else []) + (["新增system.ai_time_plans"] if seed else []) + (["system.onboarding_config.trial_days=0"] if trial else []) + (["system.ai_time_plans月季年价格=6900/17900/54900分"] if pricing else [])
            + (["标准时间套餐默认额度从99900分调整为999900分"] if allowance else [])}


def same_ai_config_value(before, after):
    """same_ai_config_value 精确比较完整配置JSON，避免Python把布尔值与数字或大精度小数误认成相同。"""
    if type(before) is not type(after):
        return False
    if isinstance(before, dict):
        return set(before) == set(after) and all(same_ai_config_value(value, after[key]) for key, value in before.items())
    if isinstance(before, list):
        return len(before) == len(after) and all(same_ai_config_value(left, right) for left, right in zip(before, after))
    return before == after


def verify_ai_url_upgrade(before, after, migration=AI_URL_MIGRATION):
    """verify_ai_url_upgrade 按固定迁移逐行核对两表，默认保留0127语义，不输出配置正文。"""
    require(migration in AI_URL_RULES, "AI地址迁移不在已批准的两个固定版本中")
    digest, old_urls, target_url = AI_URL_RULES[migration]
    tables = {"user_ai_configs", "system_configs"}
    require(isinstance(before, dict) and isinstance(after, dict) and set(before) == set(after) == tables,
            "AI地址迁移缺少两张完整配置表")
    counts = {}
    for table in sorted(tables):
        require(isinstance(before[table], list) and isinstance(after[table], list), "AI配置完整行快照格式异常")
        old = keyed_rows(before[table], "id") if before[table] else {}
        new = keyed_rows(after[table], "id") if after[table] else {}
        require(set(old) == set(new), "AI地址迁移增删了原配置行")
        changed = 0
        for key, row in old.items():
            expected = copy.deepcopy(row)
            if table == "user_ai_configs":
                require("base_url" in row, "个人AI配置缺少原接口字段")
                value = row["base_url"]
                if isinstance(value, str) and value.strip(" ").lower() in old_urls:
                    expected["base_url"] = target_url
            elif row.get("config_key") == "system.app_config" and isinstance(row.get("config_value"), dict):
                value = row["config_value"]
                builtin = value.get("builtin_ai")
                if builtin is None or isinstance(builtin, dict):
                    address = builtin.get("public_base_url") if builtin is not None else None
                    if address is None or isinstance(address, str) and (
                            address.strip(" ") == "" or address.strip(" ").lower() in old_urls):
                        expected["config_value"]["builtin_ai"] = dict(builtin or {}, public_base_url=target_url)
            require(same_ai_config_value(new[key], expected), "AI地址迁移改动了未批准的地址、密钥、模型、时间或其他配置字段")
            changed += not same_ai_config_value(expected, row)
        counts[table] = changed
    return {"filename": migration, "sha256": digest,
            "exact_url_data_change_verified": True, "changed_rows": counts, "target_url": target_url,
            "legacy_data_scope": "all_original_rows_and_fields_except_verified_builtin_ai_public_urls",
            "allowed_data_changes": ["user_ai_configs.base_url",
                                     "system_configs[system.app_config].config_value.builtin_ai.public_base_url"]}


def without_retired_fact_data(toc):
    """without_retired_fact_data 仅省略已取消统计表的一项数据，其他表数据、表定义和索引完整保留。"""
    lines = toc.splitlines(keepends=True)
    matches = [index for index, line in enumerate(lines)
               if re.match(rb"^[0-9]+; [0-9]+ [0-9]+ TABLE DATA public system_stat_facts(?: |\r?$)", line)]
    require(len(matches) == 1, "完整备份必须有且只有一项原统计表数据，禁止扩大恢复省略范围")
    lines[matches[0]] = b"; user-authorized retired statistics data: " + lines[matches[0]]
    return b"".join(lines)


def archived_fact_snapshot(container, dump):
    """archived_fact_snapshot 从完整备份流式读出退役表COPY数据并校验可解压性、行数和摘要，不落盘或执行SQL。"""
    digest, rows, seen, reading, complete = hashlib.sha256(), 0, False, False, False
    with dump.open("rb") as source, tempfile.TemporaryFile() as errors:
        process = subprocess.Popen(["docker", "exec", "-i", container, "pg_restore", "--data-only", "--schema=public", "--table=system_stat_facts", "--file=-"],
                                   stdin=source, stdout=subprocess.PIPE, stderr=errors)
        try:
            for line in process.stdout:
                if line.startswith(b"COPY public.system_stat_facts (") and line.rstrip().endswith(b"FROM stdin;"):
                    require(not seen, "退役表归档存在多个COPY数据段")
                    seen, reading = True, True
                elif reading and line.rstrip(b"\r\n") == b"\\.":
                    reading, complete = False, True
                elif reading:
                    digest.update(line)
                    rows += 1
            require(process.wait(timeout=630) == 0 and seen and complete and not reading,
                    "退役统计表的完整备份数据无法完整读出，不继续迁移")
        finally:
            process.stdout.close()
            if process.poll() is None:
                process.kill()
                process.wait()
    return {"rows": rows, "sha256": digest.hexdigest(), "digest_format": "backup_COPY_data_sha256",
            "restored_into_isolated_database": False}


def verify_fact_retirement(before, after, snapshot, backup_sha256, migration_sha256):
    """verify_fact_retirement 只允许用户取消的重复统计表转为无存储视图；其他旧表仍逐字段完整核验。"""
    require(FACT_TABLE in before["tables"] and FACT_TABLE not in after["tables"]
            and after.get("views", {}).get(FACT_TABLE, {}).get("kind") == "v",
            "取消统计明细后必须保留无存储的旧版查询视图")
    require(not any("capture_system_stat" in name for name in after.get("functions", {}))
            and not any(name.startswith("system_stat_") for table in after["tables"].values()
                        for name in table.get("triggers", {})), "统计明细采集仍在运行")
    require(isinstance(snapshot, dict) and isinstance(snapshot.get("rows"), int) and snapshot["rows"] >= 0
            and all(re.fullmatch(r"[0-9a-f]{64}", value or "") for value in
                    (snapshot.get("sha256"), backup_sha256, migration_sha256)), "取消统计明细缺少完整备份及旧表摘要")
    return {"table": FACT_TABLE, "before": snapshot, "backup_sha256": backup_sha256,
            "migration_sha256": migration_sha256, "replacement": "non_materialized_view",
            "user_authorized_projection_retirement": True}


def runtime_retirement_receipts(migrations, approved, originals, baseline, backup_sha):
    """退役前核对独立 SQL、已上线的 Redis 版本、完整备份及两张临时表的行摘要，拒绝捎带其他迁移。"""
    require(tuple(migrations) == (RUNTIME_RETIREMENT,) and approved.get(RUNTIME_RETIREMENT) == RUNTIME_SHA256,
            "运行日志退役只允许独立执行已核对的固定迁移")
    require(all(originals.get(role, {}).get("Config", {}).get("Labels", {}).get("goodhr.source_commit") == RUNTIME_ROLLBACK
                for role in ("backend", "frontend")), "线上回退组合尚未确认使用 Redis 日志")
    records = []
    for name in RUNTIME_TABLES:
        old = baseline.get(name.replace(".", "\t", 1), {})
        require(isinstance(old.get("rows"), int) and old["rows"] >= 0 and all(
            re.fullmatch("[0-9a-f]{64}", value or "") for value in (old.get("sha256"), backup_sha)),
            "缺少日志退役前的完整备份或数据摘要")
        records.append({"table": name, "before": old, "backup_sha256": backup_sha, "migration_sha256": RUNTIME_SHA256,
                        "replacement": "redis_per_user_1000_sliding_72h", "rollback_commit": RUNTIME_ROLLBACK})
    return records


def check_archives(candidate, rollback, ledger, source):
    """check_archives 从干净源码和候选镜像自动冻结新增SQL，旧SQL逐字节不变，不依赖人工名单。"""
    require(ledger and rollback and set(rollback) <= set(ledger) <= set(candidate),
            "候选、回退与实际账本的迁移集合不符")
    require(all(candidate[name] == value for name, value in rollback.items()), "既有迁移SQL被修改")
    source_files = {path.name: path for path in source.glob("*.sql") if not path.name.endswith(".down.sql")}
    require(set(candidate) == set(source_files), "候选镜像没有完整携带本次源码迁移")
    for name, value in candidate.items():
        require(re.fullmatch(r"[0-9]{4}_[a-z0-9_]+\.sql", name) is not None
                and not source_files[name].is_symlink() and source_files[name].read_bytes() == value,
                "镜像内迁移与本次干净源码不一致：" + name)
    return {name: hashlib.sha256(candidate[name]).hexdigest() for name in sorted(set(candidate) - set(rollback))}


def check_ledger(before, after, start, end, migrations):
    """check_ledger 精确保留旧账本全部字段，只追加本次自动冻结的迁移并核对真实执行窗口。"""
    old = {row["filename"]: row for row in before}
    new = {row["filename"]: row for row in after}
    require(len(old) == len(before) and len(new) == len(after)
            and not set(old) & set(migrations)
            and set(new) == set(old) | set(migrations), "升级账本数量或集合不符")
    require(all(new[name] == row for name, row in old.items()), "旧迁移账本或原执行时间改变")
    for name in migrations:
        require(set(new[name]) == set(before[0]), "新增迁移账本字段异常")
        in_window(new[name]["applied_at"], start, end)


def check_library(before, after, sql, start, end):
    """check_library 独立核对唯一默认话术种子，保留自定义、原ID和创建时间，不忽略整张配置表。"""
    require(len(before) <= 1 and len(after) == 1, "默认话术记录缺失或重复")
    previous = json.loads(re.search(r"\$previous_library\$(.*?)\$previous_library\$", sql, re.S).group(1))
    latest = json.loads(re.search(r"\$new_library\$(.*?)\$new_library\$", sql, re.S).group(1))
    row = after[0]
    if not before:
        require(set(row) == {"id", "config_key", "config_value", "description", "enabled", "created_at", "updated_at"}
                and row["config_key"] == LIBRARY and row["config_value"] == latest
                and row["description"] == "岗位自动回复默认话术与可勾选的常用条件" and row["enabled"] is True,
                "默认话术新增记录不符合固定种子")
        uuid.UUID(row["id"])
        in_window(row["created_at"], start, end)
        in_window(row["updated_at"], start, end)
    elif before[0]["config_value"] == previous:
        expected = dict(before[0], config_value=latest, updated_at=row["updated_at"])
        require(row == expected, "内置话术升级改变了其他字段")
        in_window(row["updated_at"], start, end)
    else:
        require(row == before[0], "自定义或清空的默认话术被修改")


class AutomaticUpgradeRehearsal(ScreeningRehearsal):
    """复用备份、隔离网络、只读配对探测和回退登记，新增SQL自动按本次源码冻结后验收。"""

    migrations = ()

    def restore_data_options(self, dump):
        """restore_data_options 先冻结镜像SQL和真实账本；仅在本次退役迁移中跳过已完整归档的统计数据。"""
        candidate = self.migration_archive(self.candidate["backend"], "candidate")
        rollback = self.migration_archive(self.rollback["backend"], "rollback")
        ledger = command(["docker", "exec", self.production_pg["Id"], "psql", "-XqAt", "-v", "ON_ERROR_STOP=1",
                          "-U", self.args.postgres_user, "-d", self.args.database, "-c",
                          "SELECT filename FROM public.schema_migrations ORDER BY filename;"]).decode().splitlines()
        check_archives(candidate, rollback, ledger, Path(self.args.source_root) / "cloud/backend/db/migrations")
        self.restore_archives, self.restore_initial_ledger = (candidate, rollback), ledger
        if FACT_RETIREMENT not in set(candidate) - set(ledger):
            return []
        self.backed_up_retired_facts = archived_fact_snapshot(self.pg, dump)
        save_json(self.directory / "retired-statistics-backup.json", {
            "table": FACT_TABLE, "backup_sha256": digest_file(dump), **self.backed_up_retired_facts,
        }, exclusive=True)
        path = self.directory / "restore-without-retired-statistics.list"
        path.write_bytes(without_retired_fact_data((self.directory / "database-toc.txt").read_bytes()))
        path.chmod(0o600)
        target = "/tmp/goodhr-restore-without-retired-statistics.list"
        command(["docker", "cp", str(path), self.pg + ":" + target])
        return ["--use-list", target]

    def library_rows(self):
        """library_rows 仅在内存读取唯一种子记录，不把用户话术或其他配置值写入日志。"""
        return [json.loads(row) for row in self.psql(
            "SELECT row_to_json(t)::text FROM public.system_configs t "
            "WHERE config_key='system.auto_reply_library';").decode().splitlines()]

    def time_config_rows(self):
        """仅在内存比较完整配置表，不将密钥或配置正文写入发布记录。"""
        return [json.loads(row, parse_float=Decimal) for row in self.psql(
            "SELECT row_to_json(t)::text FROM public.system_configs t ORDER BY id;").decode().splitlines()]

    def ai_url_rows(self, preserve_default_library=False):
        """ai_url_rows 仅在内存读取两张完整配置表，精确保留JSON小数且不记录密钥或配置正文。"""
        result = {}
        for table in ("user_ai_configs", "system_configs"):
            condition = " WHERE config_key<>'system.auto_reply_library'" if table == "system_configs" and preserve_default_library else ""
            result[table] = [json.loads(row, parse_float=Decimal) for row in self.psql(
                "SELECT row_to_json(t)::text FROM public." + table + " t" + condition + " ORDER BY id;").decode().splitlines()]
        return result

    def restore(self):
        """restore 在内部PG自动试跑本次新SQL，保护旧字段和账本，历史默认话术种子继续按原摘要单独核验。"""
        require(self.additive is None, "自动升级不得混用其他迁移例外")
        self.retired_projections = []
        self.builtin_ai_url_change = None
        Rehearsal.restore(self)
        self.before_filenames, self.before_fingerprint = list(self.filenames), self.fingerprint
        self.before_ledger, self.before_schema = self.ledger_records(), self.database_schema()
        if hasattr(self, "restore_archives"):
            candidate, rollback = self.restore_archives
            require(sorted(self.restore_initial_ledger) == sorted(self.before_filenames), "完整备份与真实迁移账本不一致")
        else:
            candidate = self.migration_archive(self.candidate["backend"], "candidate")
            rollback = self.migration_archive(self.rollback["backend"], "rollback")
        source = Path(self.args.source_root) / "cloud/backend/db/migrations"
        self.approved = check_archives(candidate, rollback, self.before_filenames, source)
        self.migrations = tuple(sorted(set(candidate) - set(self.before_filenames)))
        self.before_filenames = sorted(rollback)
        if not self.migrations:
            self.migrated_schema, self.migrated_ledger = self.before_schema, self.before_ledger
            self.psql("REVOKE CREATE ON SCHEMA public FROM rehearsal_app;")
            return
        library_migration = "0121_auto_reply_wechat_defaults.sql"
        library_upgrade = library_migration in self.migrations and self.approved[library_migration] == APPROVED[library_migration]
        columns = {name.replace(".", "\t", 1): [col["name"] for col in value["columns"]]
                   for name, value in self.before_schema["tables"].items() if name != "public.schema_migrations"}
        ai_url_migrations = [name for name in self.migrations if name in AI_URL_RULES]
        require(len(ai_url_migrations) <= 1, "0127和0128不能在同轮使用地址变更例外，需分别完成隔离验收")
        ai_url_upgrade = ai_url_migrations[0] if ai_url_migrations else None
        if ai_url_upgrade:
            require(self.approved.get(ai_url_upgrade) == AI_URL_RULES[ai_url_upgrade][0],
                    "AI地址迁移SQL不是已批准的精确版本，禁止使用数据变更例外")
            for table in ("public\tuser_ai_configs", "public\tsystem_configs"):
                require(table in columns, "AI地址迁移缺少完整旧配置表")
                columns.pop(table)
        time_migrations = [name for name in self.migrations if name in TIME_CONFIG_MIGRATIONS]
        self.time_package_config_change = None
        if time_migrations:
            require(not ai_url_upgrade and not library_upgrade, "套餐配置升级需在历史AI地址和话术升级完成后单独验收")
            for name in time_migrations:
                require(self.approved.get(name) == TIME_CONFIG_MIGRATIONS[name], "套餐迁移不是已批准的精确SQL")
            require("public\tsystem_configs" in columns, "套餐升级缺少完整配置基线")
            columns.pop("public\tsystem_configs")
        before_time_configs = self.time_config_rows() if time_migrations else None
        before_ai_urls = self.ai_url_rows(library_upgrade) if ai_url_upgrade else None
        retirement = FACT_RETIREMENT in self.migrations
        if retirement:
            require(FACT_TABLE in self.before_schema["tables"] and FACT_TABLE.replace(".", "\t", 1) in self.baseline,
                    "取消统计明细缺少真实旧表基线")
            # 只有用户明确取消的冗余投影可退役；业务表、账本和其他统计数据仍完整比较。
            columns.pop(FACT_TABLE.replace(".", "\t", 1))
            if hasattr(self, "backed_up_retired_facts"):
                require(self.baseline[FACT_TABLE.replace(".", "\t", 1)]["rows"] == 0, "已取消统计数据被重新恢复到副本")
        retired_logs = []
        if RUNTIME_RETIREMENT in self.migrations:
            retired_logs = runtime_retirement_receipts(self.migrations, self.approved, self.originals, self.baseline,
                                                       digest_file(self.directory / "database.dump"))
            for name in RUNTIME_TABLES:
                columns.pop(name.replace(".", "\t", 1))
            require("public\tposition_log_shares" in columns, "诊断分享快照必须参与逐行比对")
        baseline = self.database_snapshot(columns, preserve_default_library=library_upgrade)
        before_library = self.library_rows() if library_upgrade else None
        statements = ["BEGIN;"]
        for name in self.migrations:
            statements.extend([candidate[name].decode(),
                               "INSERT INTO public.schema_migrations(filename) VALUES ('" + name + "');"])
        statements.append("COMMIT;")
        expected_schema = self.reference_schema(statements)
        start = self.psql("SELECT clock_timestamp()::text;").decode().strip()
        self.psql("\n".join(statements))
        end = self.psql("SELECT clock_timestamp()::text;").decode().strip()
        assert_preserved(baseline, self.database_snapshot(columns, preserve_default_library=library_upgrade))
        if time_migrations:
            self.time_package_config_change = verify_time_config_upgrade(before_time_configs, self.time_config_rows(), time_migrations, start, end)
        if ai_url_upgrade:
            self.builtin_ai_url_change = verify_ai_url_upgrade(before_ai_urls, self.ai_url_rows(library_upgrade), ai_url_upgrade)
        ledger, schema = self.ledger_records(), self.database_schema()
        check_ledger(self.before_ledger, ledger, start, end, self.migrations)
        if library_upgrade:
            check_library(before_library, self.library_rows(), candidate[library_migration].decode(), start, end)
        require(schema == expected_schema, "恢复库DDL与同一固定SQL的结构参考库不一致")
        retired_projections = []
        if retirement:
            retired_projections.append(verify_fact_retirement(
                self.before_schema, schema, getattr(self, "backed_up_retired_facts", self.baseline[FACT_TABLE.replace(".", "\t", 1)]),
                digest_file(self.directory / "database.dump"), self.approved[FACT_RETIREMENT]))
            save_json(self.directory / "retired-statistics-projection.json", retired_projections[0], exclusive=True)
        if retired_logs:
            require(set(self.before_schema["tables"]) - set(schema["tables"]) == set(RUNTIME_TABLES)
                    and set(schema["tables"]) <= set(self.before_schema["tables"])
                    and schema["views"].get(FACT_TABLE, {}).get("kind") == "v",
                    "日志迁移影响了其他表或统计视图")
            save_json(self.directory / "retired-runtime-logs.json", {"tables": retired_logs}, exclusive=True)
            retired_projections.extend(retired_logs)
        self.retired_projections = retired_projections
        self.psql("GRANT SELECT ON ALL TABLES IN SCHEMA public TO rehearsal_app; "
                  "REVOKE CREATE ON SCHEMA public FROM rehearsal_app;")
        self.filenames, self.baseline = self.ledger(), self.database_snapshot()
        self.fingerprint = migration_fingerprint(self.filenames)
        self.migrated_schema, self.migrated_ledger = schema, ledger
        legacy_scope = "all_business_data_except_explicitly_retired_statistics_projection" if retired_projections else "all_original_data"
        if retired_logs:
            legacy_scope = RUNTIME_SCOPE
        if self.builtin_ai_url_change:
            legacy_scope = self.builtin_ai_url_change["legacy_data_scope"] + ("_and_explicitly_retired_statistics_projection" if retired_projections else "")
        if self.time_package_config_change:
            legacy_scope = "all_original_rows_except_exactly_verified_time_package_config_changes"
        save_json(self.directory / "automatic-upgrade.json", {
            "time_package_config_change": self.time_package_config_change,
            "approved_sha256": self.approved, "old_projected_data_preserved": not bool(retired_projections),
            "all_business_data_preserved": True,
            "default_library_verified": library_upgrade, "old_ledger_preserved": True,
            "schema_verified": True, "execution": "fixed_image_sql_in_restored_database",
            "application_read_only": True, "before_fingerprint": self.before_fingerprint,
            "after_fingerprint": self.fingerprint,
            "retired_non_business_projections": retired_projections,
            "builtin_ai_url_change": self.builtin_ai_url_change,
            "legacy_data_scope": legacy_scope,
            "allowed_data_changes": self.builtin_ai_url_change["allowed_data_changes"] if self.builtin_ai_url_change else [],
        }, exclusive=True)

    def pair(self, label, images):
        """pair 沿用完整组合验收，将明确取消的非业务投影及备份摘要写入两份回退兼容报告。"""
        super().pair(label, images)
        if self.retired_projections:
            self.reports[label]["retired_non_business_projections"] = self.retired_projections
        if self.builtin_ai_url_change:
            self.reports[label]["builtin_ai_url_change"] = self.builtin_ai_url_change
        if self.retired_projections or self.builtin_ai_url_change:
            save_json(self.directory / (label + "-pair-summary.json"), self.reports[label])

    def finish(self):
        """finish 保留原发布证据和回退登记，并显式披露用户授权移除的统计投影，不能冒充保留该表数据。"""
        super().finish()
        if self.retired_projections or self.builtin_ai_url_change:
            path = self.root / "isolated-validation.json"
            evidence = json.loads(path.read_text())
            if self.retired_projections:
                evidence["retired_non_business_projections"] = self.retired_projections
                evidence["legacy_data_scope"] = (RUNTIME_SCOPE if RUNTIME_RETIREMENT in self.migrations
                                                 else "all_business_data_except_explicitly_retired_statistics_projection")
            if self.builtin_ai_url_change:
                evidence["builtin_ai_url_change"] = self.builtin_ai_url_change
                evidence["legacy_data_scope"] = self.builtin_ai_url_change["legacy_data_scope"] + ("_and_explicitly_retired_statistics_projection" if self.retired_projections else "")
                evidence["allowed_data_changes"] = self.builtin_ai_url_change["allowed_data_changes"]
            save_json(path, evidence)


if __name__ == "__main__":
    try:
        sys.exit(main(AutomaticUpgradeRehearsal))
    except (CutoverError, OSError, ValueError, subprocess.TimeoutExpired) as error:
        print(json.dumps({"success": False, "error": str(error)}, ensure_ascii=False), file=sys.stderr)
        sys.exit(1)
