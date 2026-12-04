"""文件作用：准备GoodHR私有迁移配置及全新测试团队，沿用正式容器挂载，不覆盖已有账号或输出凭证。"""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from release_rehearse import dsn_database


def run(args, data=None):
    """执行固定Docker命令，只把非敏感结果返回调用者，失败不打印可能含连接配置的标准错误。"""
    result = subprocess.run(args, input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if result.returncode:
        raise RuntimeError("受限Docker操作未成功，未覆盖配置或已有账号")
    return result.stdout


def private_directory(path):
    """校验绝对私有目录，不跟随链接或接受其他用户可读写的目录。"""
    path = Path(path)
    if not path.is_absolute() or path.resolve() != path:
        raise RuntimeError("必须使用不含链接的绝对目录")
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    if not path.is_dir() or path.stat().st_mode & 0o077:
        raise RuntimeError("私有目录权限必须为0700")
    return path


def save_private(path, value):
    """只新建0600凭证文件，已有文件保持原样，避免重复执行覆盖测试密码。"""
    path = Path(path)
    private_directory(path.parent)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "w") as stream:
        json.dump(value, stream, ensure_ascii=False)
        stream.flush()
        os.fsync(stream.fileno())


def inspect_backend(name, release):
    """固定生产角色及已核准版本，避免同机其他项目或过期容器被当成目标。"""
    value = json.loads(run(["docker", "inspect", name]))[0]
    labels = value["Config"].get("Labels") or {}
    if name != "goodhr-production-backend-1" or labels.get("goodhr.release.id") != release or labels.get("com.docker.compose.project") != "goodhr-production" or not value["State"]["Running"]:
        raise RuntimeError("正式容器角色或实际版本已变化，请重新核对")
    return value


def prepare(backend, key_file, public_url, enabled):
    """从唯一签名材料生成独立配置，复用既有logs挂载的私有子目录，不公开到uploads。"""
    key_file = Path(key_file)
    if not key_file.is_absolute() or key_file.is_symlink() or key_file.stat().st_mode & 0o077:
        raise RuntimeError("集成密钥必须使用0600普通文件")
    secret = key_file.read_text().strip()
    if not re.fullmatch(r"[A-Za-z0-9_+/=-]{32,256}", secret):
        raise RuntimeError("集成密钥长度或编码不符合要求")
    if not public_url.startswith("https://") or "@" in public_url or "?" in public_url:
        raise RuntimeError("正式公开地址必须使用HTTPS")
    matches = [item for item in backend["Mounts"] if item["Destination"] == "/app/logs" and item["Type"] == "bind" and item["RW"]]
    if len(matches) != 1:
        raise RuntimeError("未找到唯一的正式logs持久挂载")
    directory = private_directory(Path(matches[0]["Source"]) / ".goodtalent")
    path = directory / "integration.json"
    config = {"enabled": enabled, "key_id": "goodtalent-prod-v1", "secret": secret, "source_instance_id": "goodtalent-prod", "public_url": public_url.rstrip("/"), "files_dir": "/app/logs/.goodtalent/files", "max_file_mib": 20}
    save_private(path, config)
    private_directory(directory / "files")
    print("已新建0600接收配置；启用状态=" + str(enabled) + "；凭证未输出")


def create_account(container, database, postgres_user, email, path):
    """用数据库随机数创建全新账号和独立团队，强密码只写0600文件，事务拒绝已有邮箱。"""
    if not re.fullmatch(r"[a-z0-9_.+-]+@[a-z0-9.-]+", email) or not email.startswith("goodtalent-migration-test-"):
        raise RuntimeError("本工具只创建明确命名的迁移测试邮箱")
    path = Path(path)
    private_directory(path.parent)
    # 先独占创建输出文件，密码生成与业务提交发生后不再冒险覆盖其他文件。
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    sql = f"""BEGIN;
DO $$ BEGIN
 IF to_regclass('public.goodtalent_batches') IS NULL THEN RAISE EXCEPTION 'receiver schema missing'; END IF;
 IF EXISTS(SELECT 1 FROM users WHERE lower(email)='{email}') THEN RAISE EXCEPTION 'test account already exists'; END IF;
END $$;
WITH password AS MATERIALIZED(SELECT encode(gen_random_bytes(24),'hex')||'aA1!' AS value),
team AS(INSERT INTO tenants(name,owner_email) VALUES('GoodTalent迁移专用测试团队','{email}') RETURNING id),
account AS(INSERT INTO users(email,tenant_id,role,status,password_hash)
 SELECT '{email}',team.id,'admin','active',crypt(password.value,gen_salt('bf',10)) FROM team,password RETURNING id,tenant_id)
SELECT json_build_object('email','{email}','password',password.value,'tenant_id',account.tenant_id,'user_id',account.id) FROM account,password;
COMMIT;"""
    try:
        result = run(["docker", "exec", "-i", container, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", postgres_user, "-d", database], sql.encode())
        value = json.loads(result)
        with os.fdopen(descriptor, "w") as stream:
            descriptor = None
            json.dump(value, stream)
            stream.flush()
            os.fsync(stream.fileno())
        print("已创建测试邮箱=" + value["email"] + " 团队=" + value["tenant_id"] + "；密码仅在0600文件")
    finally:
        if descriptor is not None:
            os.close(descriptor)
            # 失败时保留空文件，避免无法判断事务是否提交时重试覆盖凭证。


def canonical_customer(container, database, postgres_user, batch, source, team):
    """只从已批准冻结快照预建一条测试团队客户；不修改源快照、不代做复用决定、不回显公司资料。"""
    if not all(re.fullmatch(r"[0-9a-f-]{36}", value or "") for value in (batch, team)) or not re.fullmatch(r"[0-9]{1,20}", source or ""):
        raise RuntimeError("请提供已核对的批次、团队UUID和数字来源编号")
    sql = f"""BEGIN;
CREATE TEMP TABLE canonical_input ON COMMIT DROP AS
 SELECT i.payload,p.email,b.target_tenant FROM goodtalent_items i
 JOIN goodtalent_batches b ON b.id=i.batch_id JOIN users p ON p.id=b.approved_by JOIN tenants t ON t.id=b.target_tenant
 WHERE b.id='{batch}' AND b.target_tenant='{team}' AND i.entity_type='customers' AND i.source_id='{source}'
 AND b.status IN ('ready','needs_resolution') AND i.state IN ('validated','conflict')
 AND p.tenant_id=b.target_tenant AND p.role='admin' AND p.status='active'
 AND p.email LIKE 'goodtalent-migration-test-%' AND t.name='GoodTalent迁移专用测试团队';
COMMENT ON TABLE canonical_input IS '本事务已批准的冻结客户输入，提交时自动删除';
COMMENT ON COLUMN canonical_input.payload IS '来源完整业务快照，仅在事务内使用';
COMMENT ON COLUMN canonical_input.email IS '当前目标管理员邮箱';
COMMENT ON COLUMN canonical_input.target_tenant IS '已核对的独立测试团队';
DO $$ BEGIN
 IF (SELECT count(*) FROM canonical_input)<>1 THEN RAISE EXCEPTION 'approved frozen customer not found'; END IF;
 IF EXISTS(SELECT 1 FROM canonical_input WHERE CASE WHEN jsonb_typeof(payload->'materials')='array' THEN jsonb_array_length(payload->'materials')>0 ELSE payload->'materials' IS NOT NULL AND payload->'materials'<>'null'::jsonb END) THEN RAISE EXCEPTION 'materials require separate approval'; END IF;
END $$;
WITH input AS(SELECT gen_random_uuid()::text AS target_id,* FROM canonical_input),
created AS(INSERT INTO headhunter_customers(id,tenant_id,name,code,owner_email,status,payload)
 SELECT target_id,target_tenant,payload->>'name',coalesce(payload->>'code',''),email,coalesce(payload->>'status','potential'),
 jsonb_build_object('id',target_id,'tenant_id',target_tenant,'name',payload->>'name','code',coalesce(payload->>'code',''),
 'owner_email',email,'status',coalesce(payload->>'status','potential'),'short_name',coalesce(payload->>'shortName',''),
 'industry',coalesce(payload->>'industry',''),'scale',coalesce(payload->>'scale',''),'city',coalesce(payload->>'city',''),
 'source',coalesce(payload->>'source',''),'contacts',CASE WHEN jsonb_typeof(payload->'contacts')='array' AND jsonb_array_length(payload->'contacts')>0 THEN payload->'contacts' WHEN coalesce(payload->>'contactName','')<>'' OR coalesce(payload->>'contactPhone','')<>'' THEN jsonb_build_array(jsonb_build_object('name',coalesce(payload->>'contactName',''),'phone',coalesce(payload->>'contactPhone',''),'email',coalesce(payload->>'contactEmail',''))) ELSE '[]'::jsonb END,'contracts','[]'::jsonb,
 'remark',coalesce(payload->>'remark',''),'revision',1,'canonical_migration_batch','{batch}','canonical_source_id','{source}')
 FROM input RETURNING id)
SELECT id FROM created;
COMMIT;"""
    result = run(["docker", "exec", "-i", container, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", postgres_user, "-d", database], sql.encode()).decode().strip()
    if not re.fullmatch(r"[0-9a-f-]{36}", result):
        raise RuntimeError("客户创建结果无法确认，请先核对，不要重复创建")
    print("已预建目标客户=" + result + "；原资料未回显；请重新预检后对两条来源明确复用。撤回保留此预建客户。")


def main():
    """所有生产操作均绑定已观察的发布版本，配置准备和账号创建分别执行。"""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["prepare", "account", "canonical"])
    parser.add_argument("--backend", default="goodhr-production-backend-1")
    parser.add_argument("--expected-release", required=True)
    parser.add_argument("--key-file", default="/root/.config/goodtalent-goodhr/integration.key")
    parser.add_argument("--public-url", default="https://goodhr.58it.cn")
    parser.add_argument("--enabled", action="store_true")
    parser.add_argument("--email", default="goodtalent-migration-test-20261204@58it.cn")
    parser.add_argument("--account-file", default="/root/.config/goodtalent-goodhr/goodhr-test-account.json")
    parser.add_argument("--batch")
    parser.add_argument("--source-id")
    parser.add_argument("--team")
    args = parser.parse_args()
    backend = inspect_backend(args.backend, args.expected_release)
    if args.action == "prepare":
        prepare(backend, args.key_file, args.public_url, args.enabled)
    else:
        env = dict(row.split("=", 1) for row in backend["Config"]["Env"])
        database = dsn_database(env.get("GOODHR_PG_DSN", ""))
        postgres = json.loads(run(["docker", "inspect", "postgres"]))[0]
        pg_env = dict(row.split("=", 1) for row in postgres["Config"]["Env"])
        if args.action == "account":
            create_account("postgres", database, pg_env.get("POSTGRES_USER", "postgres"), args.email, args.account_file)
        else:
            canonical_customer("postgres", database, pg_env.get("POSTGRES_USER", "postgres"), args.batch, args.source_id, args.team)


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError) as error:
        print("迁移接收配置未完成：" + str(error), file=sys.stderr)
        sys.exit(1)
