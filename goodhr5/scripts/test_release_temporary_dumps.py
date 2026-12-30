"""文件作用：在独立临时目录验证新发布快照只在正式成功后结束，不访问生产库或 Docker。"""

from contextlib import nullcontext
import os
from pathlib import Path
import socket
import tempfile
import unittest
from unittest.mock import Mock, patch

import release_archive_retention as archives
import release_hygiene as hygiene
from release_retention import GuardError
import release_temporary_dumps as dumps


class TemporaryDumpTests(unittest.TestCase):
    """模拟一轮独立验收、切换和发布后的文件生命周期。"""

    def setUp(self):
        """准备两份本轮快照、历史和日常备份、完整发布凭据及模拟运行组合。"""
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        base = Path(temp.name).resolve()
        self.root = base / "release"
        self.job = self.root / "auto-new"
        self.commit = "a" * 40
        (self.job / "rehearsal").mkdir(parents=True)
        self.old, self.daily = self.root / "old/database.dump", base / "daily/today.dump"
        for path in (self.old, self.daily):
            path.parent.mkdir()
            path.write_bytes(b"previous")
        self.marker = self.job / "temporary-dumps.commit"
        self.marker.write_text(self.commit)
        self.files = [self.job / name for name in dumps.FILES]
        for path in self.files:
            path.write_bytes(b"PGDMP" + path.parent.name.encode())
        hygiene.write_json(self.job / "rehearsal/baseline.json", {"dump_sha256": dumps.digest_file(self.files[0])})
        common = dict(host=socket.gethostname(), release_id=self.job.name, source_commit=self.commit, success=True)
        self.images = {"backend": "sha256:" + "a" * 64, "frontend": "sha256:" + "b" * 64}
        self.ids = {"backend": "c" * 64, "frontend": "d" * 64}
        proof = dict(common, stage="isolated_validation", legacy_data_preserved=True, rollback_verified=True,
                     backend_image=self.images["backend"], frontend_image=self.images["frontend"])
        hygiene.write_json(self.job / "isolated-validation.json", proof)
        self.result = dict(common, stage="production_activation", images=self.images, containers=self.ids,
                           database_restored=False)
        self.result_path = self.job / "production-result.json"
        hygiene.write_json(self.result_path, self.result)
        self.registry = self.job / "retention-registry.json"
        hygiene.write_json(self.registry, {"current_migration_fingerprint": "v"})
        self.live = {"host": common["host"], "containers": [
            {"Name": "/goodhr-production-" + r + "-1", "Image": image, "Running": True, "Id": self.ids[r]}
            for r, image in self.images.items()], "images": {
                i: {"ReleaseId": self.job.name, "Created": "2026-12-30T00:00:00Z"} for i in self.images.values()}}
        self.reader = Mock()
        self.reader.snapshot.return_value = self.live
        self.reader.migration_fingerprint.return_value = "v"
        self.safety = Mock()
        self.safety.containers.return_value = []
        self.safety.mounts.return_value = []
        record = dict(proof, evidence_path=str(self.job / "isolated-validation.json"), evidence_sha256="e" * 64)
        for p in (patch.object(hygiene, "RELEASE_ROOT", self.root),
                  patch.object(archives, "RELEASE_ROOT", self.root),
                  patch.object(archives, "verified_records", return_value=([record], [])),
                  patch.object(dumps, "DockerRetention", return_value=self.reader),
                  patch.object(dumps, "SafetyReader", return_value=self.safety),
                  patch.object(dumps, "deployment_locks", return_value=nullcontext()),
                  patch.dict(os.environ, GOODHR_RELEASE_KEEP_ARTIFACTS="0")):
            p.start()
            self.addCleanup(p.stop)
        self.plan = self.job / dumps.PLAN
        hygiene.write_json(self.plan, dumps.snapshot(self.job, self.commit))
        self.sha = dumps.digest_file(self.plan)

    def finish(self):
        """调用与正式入口相同的清单重验和结束逻辑。"""
        dumps.finish(self.job, self.commit, self.sha, self.registry)

    def assert_preserved(self):
        """遇到失败或不确定条件，必须在第一份文件删除前停下。"""
        with self.assertRaises((ValueError, OSError, GuardError)):
            self.finish()
        self.assertTrue(all(p.exists() for p in self.files))
        self.assertFalse((self.job / dumps.RECEIPT).exists())

    def test_success_retains_history_and_evidence(self):
        """成功时准确回收两份快照，归档工具之后能复核收尾凭据。"""
        self.finish()
        self.assertFalse(any(p.exists() for p in self.files))
        for p in (self.old, self.daily):
            self.assertEqual(p.read_bytes(), b"previous")
        context = archives.protected_context(self.registry, self.reader)
        self.assertIn(str(self.job / dumps.RECEIPT), [r["path"] for r in context["protected_files"]])
        self.plan.write_text("{}")
        with self.assertRaises(GuardError):
            archives.protected_context(self.registry, self.reader)

    def test_failed_activation(self):
        """正式激活失败时保留验收和切换两份快照。"""
        dumps.save_json(self.result_path, dict(self.result, success=False))
        self.assert_preserved()

    def test_failed_rollback_check(self):
        """隔离演练没有验证回退时不能登记临时快照。"""
        proof = self.job / "isolated-validation.json"
        dumps.save_json(proof, dict(dumps.read_json(proof)[0], rollback_verified=False))
        with self.assertRaises((ValueError, GuardError)):
            dumps.snapshot(self.job, self.commit)
        self.assert_preserved()

    def test_hardlink(self):
        """其他位置仍有文件硬链接时不清理。"""
        os.link(self.files[0], self.job / "another.dump")
        self.assert_preserved()

    def test_old_release(self):
        """没有新发布标记的历史目录不可追溯处理。"""
        self.marker.unlink()
        self.assert_preserved()

    def test_active_restore(self):
        """失败演练库尚在时必须保留恢复来源。"""
        (self.job / "rehearsal/pgdata").mkdir()
        self.assert_preserved()

    def test_changed_last_file(self):
        """第二份快照发生变化时，第一份也不得删除。"""
        self.files[1].write_bytes(b"changed")
        self.assert_preserved()

    def test_symlink(self):
        """将目标替换为指向日备份的链接时不得触碰链接或原文件。"""
        self.files[1].unlink()
        self.files[1].symlink_to(self.daily)
        self.assert_preserved()
        self.assertEqual(self.daily.read_bytes(), b"previous")

    def test_changed_container(self):
        """镜像不变但容器已换代时不处理。"""
        self.live["containers"][0]["Id"] = "x" * 64
        self.assert_preserved()

    def test_mounted_dump(self):
        """有挂载仍在引用快照时必须拒绝。"""
        self.safety.mounts.return_value = [self.files[0]]
        self.assert_preserved()

    def test_keep(self):
        """显式保留开关优先。"""
        with patch.dict(os.environ, GOODHR_RELEASE_KEEP_ARTIFACTS="1"):
            self.assert_preserved()
