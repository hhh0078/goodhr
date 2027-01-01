"""文件作用：验证套餐升级只允许既定的套餐、价格、额度和注册赠送变化，其他配置和历史数据必须保留。"""
import copy
import hashlib
from pathlib import Path
import unittest
from release_cutover import CutoverError
from release_rehearse_auto import TIME_CONFIG_MIGRATIONS, verify_time_config_upgrade


class TimePackageReleaseTests(unittest.TestCase):
    """使用纯合成配置验证发布允许范围，不连接真实业务库。"""

    def test_exact_changes_and_rejected_drift(self):
        """只允许新增固定套餐和注册归零，其他字段、价格与更新时间的变化均拒绝。"""
        before = [{"id": "old", "config_key": "system.onboarding_config", "config_value": {
            "trial_days": 7, "wechat_follow_reward_days": 2, "local_agent": [{"version": "old"}]},
            "updated_at": "old"}]
        after = copy.deepcopy(before)
        after[0]["config_value"]["trial_days"] = 0
        plans = [{"id": key, "name": name, "duration_days": days, "price_cents": price,
                  "balance_cents": 99900, "enabled": True}
                 for key, name, days, price in (("monthly", "包月套餐", 30, 4000),
                                                ("quarterly", "季度套餐", 90, 12000),
                                                ("yearly", "包年套餐", 365, 34000))]
        after.append({"id": "11111111-1111-4111-8111-111111111111", "config_key": "system.ai_time_plans",
                      "config_value": plans, "description": "AI时间套餐：价格、天数和独立可用额度（金额单位分）",
                      "enabled": True, "created_at": "2026-11-27T00:30:00Z", "updated_at": "2026-11-27T00:30:00Z"})
        migrations = [name for name in TIME_CONFIG_MIGRATIONS if not name.startswith(("0131_", "0145_"))]
        result = verify_time_config_upgrade(before, after, migrations, "2026-11-27T00:00:00Z", "2026-11-27T01:00:00Z")
        self.assertTrue(result["exact_config_changes_verified"])
        # 从旧库连续升级到最新版本时，种子套餐需同时套用之后的调价和额度调整。
        latest = copy.deepcopy(after)
        for plan, price in zip(latest[-1]["config_value"], (6900, 17900, 54900)):
            plan.update(price_cents=price, balance_cents=999900)
        verify_time_config_upgrade(before, latest, sorted(TIME_CONFIG_MIGRATIONS), "2026-11-27T00:00:00Z", "2026-11-27T01:00:00Z")
        bad = copy.deepcopy(after)
        bad[-1]["config_value"][0]["price_cents"] = 1
        with self.assertRaises(CutoverError):
            verify_time_config_upgrade(before, bad, migrations, "2026-11-27T00:00:00Z", "2026-11-27T01:00:00Z")
        for key in ("updated_at", "wechat_follow_reward_days", "local_agent"):
            damaged = copy.deepcopy(after)
            target = damaged[0] if key == "updated_at" else damaged[0]["config_value"]
            target[key] = "bad"
            with self.assertRaises(CutoverError):
                verify_time_config_upgrade(before, damaged, migrations, "2026-11-27T00:00:00Z", "2026-11-27T01:00:00Z")

    def test_greeting_limit_keeps_bonus(self):
        """仅迁移历史招呼默认值，拒绝更改注册赠送或人为设置的上限。"""
        migration = ["0137_daily_greeting_quota.sql"]
        for original, expected in [(100, 50), (25, 25), (None, 50)]:
            config = {"builtin_ai": {"signup_bonus_cents": 120}}
            if original is not None:
                config["free_daily_greet_limit"] = original
            before = [{"config_key": "system.app_config", "config_value": config, "updated_at": "keep"}]
            after = copy.deepcopy(before)
            after[0]["config_value"]["free_daily_greet_limit"] = expected
            verify_time_config_upgrade(before, after, migration, "", "")
            after[0]["config_value"]["builtin_ai"]["signup_bonus_cents"] = 0
            with self.assertRaises(CutoverError):
                verify_time_config_upgrade(before, after, migration, "", "")

    def test_only_catalog_prices_change(self):
        """新价格只改指定三档，不改天数、999额度、自定义套餐或其他配置。"""
        before = [{"id": "catalog", "config_key": "system.ai_time_plans", "updated_at": "keep", "enabled": True,
                   "config_value": [{"id": key, "price_cents": value, "balance_cents": 99900, "duration_days": days}
                                    for key, value, days in (("monthly", 4000, 30), ("quarterly", 12000, 90), ("yearly", 34000, 365), ("custom", 500, 3))]}]
        after = copy.deepcopy(before)
        for plan, price in zip(after[0]["config_value"], (6900, 17900, 54900)):
            plan["price_cents"] = price
        migrations = ["0131_ai_time_package_prices.sql"]
        verify_time_config_upgrade(before, after, migrations, "a", "b")
        for field in ("balance_cents", "duration_days"):
            broken = copy.deepcopy(after)
            broken[0]["config_value"][0][field] = 1
            with self.assertRaises(CutoverError):
                verify_time_config_upgrade(before, broken, migrations, "a", "b")
        broken = copy.deepcopy(after)
        broken[0]["updated_at"] = "changed"
        with self.assertRaises(CutoverError):
            verify_time_config_upgrade(before, broken, migrations, "a", "b")

    def test_only_standard_allowances_change(self):
        """只允许调整四档旧默认额度，拒绝误改历史配置、价格和不同目标额度。"""
        before = [{"config_key": "system.ai_time_plans", "updated_at": "keep", "config_value": [
            {"id": key, "balance_cents": amount, "price_cents": 590, "extra": True}
            for key, amount in (("2day", 99900), ("monthly", 99900), ("quarterly", 99900), ("yearly", 99900),
                                ("custom", 99900), ("monthly", 12345))]}]
        after = copy.deepcopy(before)
        for plan in after[0]["config_value"][:4]:
            plan["balance_cents"] = 999900
        migration = ["0145_ai_time_default_balance.sql"]
        verify_time_config_upgrade(before, after, migration, "", "")
        for i, field in ((0, "price_cents"), (1, "balance_cents"), (4, "balance_cents"), (5, "balance_cents")):
            broken = copy.deepcopy(after)
            broken[0]["config_value"][i][field] = 1
            with self.assertRaises(CutoverError):
                verify_time_config_upgrade(before, broken, migration, "", "")

    def test_frozen_sql(self):
        """数据变化例外只适用于本次实际审查的精确SQL。"""
        root = Path(__file__).parent.parent / "cloud/backend/db/migrations"
        for name, digest in TIME_CONFIG_MIGRATIONS.items():
            self.assertEqual(hashlib.sha256((root / name).read_bytes()).hexdigest(), digest)


if __name__ == "__main__":
    unittest.main()
