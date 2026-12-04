"""文件作用：验证迁移运维工具正确复用实际容器Env数组解析数据库，且私有配置不覆盖、密钥权限严格。"""
import contextlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import goodtalent_receiver_setup as setup


class ReceiverSetupTest(unittest.TestCase):
    """隔离验证运维边界，不访问生产容器或实际凭证。"""

    def test_account_uses_runtime_env_array(self):
        """账号工具传入完整容器Env数组，不能把DSN字符串当成数组。"""
        backend = {"Config": {"Env": ["GOODHR_PG_DSN=postgres://postgres@localhost:5432/goodhr_test?sslmode=disable"]}}
        postgres = [{"Config": {"Env": ["POSTGRES_USER=postgres"]}}]
        with patch.object(setup, "inspect_backend", return_value=backend), patch.object(setup, "run", return_value=json.dumps(postgres).encode()), patch.object(setup, "create_account") as create, patch("sys.argv", ["setup", "account", "--expected-release", "approved-test-release"]):
            setup.main()
            self.assertEqual(create.call_args.args[:3], ("postgres", "goodhr_test", "postgres"))

    def test_private_config_is_exclusive(self):
        """重复准备不会覆盖原集成密钥或改变私有文件权限。"""
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder).resolve()
            key = root / "key"
            key.write_text("a" * 64 + "\n")
            key.chmod(0o600)
            logs = root / "logs"
            logs.mkdir()
            backend = {"Mounts": [{"Destination": "/app/logs", "Type": "bind", "RW": True, "Source": str(logs)}]}
            with contextlib.redirect_stdout(io.StringIO()):
                setup.prepare(backend, key, "https://goodhr.example.test", True)
            config = logs / ".goodtalent/integration.json"
            before = config.read_bytes()
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
            with self.assertRaises(FileExistsError):
                setup.prepare(backend, key, "https://goodhr.example.test", True)
            self.assertEqual(before, config.read_bytes())

    def test_reject_public_key_permissions(self):
        """其他用户可读的签名材料不能用于准备正式配置。"""
        with tempfile.TemporaryDirectory() as folder:
            key = Path(folder).resolve() / "key"
            key.write_text("a" * 64)
            key.chmod(0o644)
            with self.assertRaises(RuntimeError):
                setup.prepare({"Mounts": []}, key, "https://goodhr.example.test", True)


if __name__ == "__main__":
    unittest.main()
