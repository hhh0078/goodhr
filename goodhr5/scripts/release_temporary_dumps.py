"""文件作用：只管理新发布本轮的两份临时数据库快照。失败、历史备份和独立日备份不参与。"""

import argparse
import os
from pathlib import Path
import socket

from release_activate import COMMIT, TAG, save_json
from release_archive_retention import protected_context
from release_hygiene import (SafetyReader, check_references, identity, real_path,
                             regular_file_sha, release_path, require)
from release_retention import DockerRetention, deployment_locks, digest_file, read_json


FILES = ("rehearsal/database.dump", "database.dump")
PLAN = "temporary-dumps.plan.json"
RECEIPT = "temporary-dumps.done.json"


def snapshot(release, commit):
    """在激活前冻结两个固定文件的身份和摘要，老版本没有新建目录标记，不能补登记。"""
    release = release_path(release)
    marker = real_path(release / "temporary-dumps.commit")
    require(TAG.fullmatch(release.name) and COMMIT.fullmatch(commit) and marker.read_text().strip() == commit,
            "发布标签或临时快照归属不符")
    require(os.environ.get("GOODHR_RELEASE_KEEP_ARTIFACTS") != "1", "本轮要求保留发布材料")
    proof, proof_sha = read_json(real_path(release / "isolated-validation.json"))
    require(proof.get("stage") == "isolated_validation" and proof.get("release_id") == release.name
            and proof.get("source_commit") == commit and proof.get("host") == socket.gethostname()
            and all(proof.get(k) is True for k in ("success", "legacy_data_preserved", "rollback_verified")),
            "本轮隔离或回退验证不完整")
    baseline, _ = read_json(real_path(release / "rehearsal/baseline.json"))
    rows = {}
    for name in FILES:
        path = real_path(release / name)
        before = identity(path)
        info = path.lstat()
        require(info.st_nlink == 1 and info.st_dev == release.stat().st_dev and info.st_size > 0
                and info.st_mtime_ns >= marker.stat().st_mtime_ns, "临时快照存在链接、跨盘或时间异常")
        rows[name] = {"identity": before, "sha256": regular_file_sha(path, before)}
    require(rows[FILES[0]]["sha256"] == baseline.get("dump_sha256"), "隔离快照与已恢复的来源不一致")
    return {"release_id": release.name, "source_commit": commit, "host": socket.gethostname(),
            "images": {role: proof[role + "_image"] for role in ("backend", "frontend")},
            "evidence_sha256": proof_sha, "files": rows}


def finish(release, commit, expected_sha, registry):
    """持部署锁核对激活结果、实际运行组合、恢复现场和完整计划，全部符合才逐个结束本轮快照。"""
    release = release_path(release)
    with deployment_locks():
        plan, sha = read_json(real_path(release / PLAN))
        require(sha == expected_sha and plan == snapshot(release, commit), "临时快照或清单已变化")
        result, result_sha = read_json(real_path(release / "production-result.json"))
        require(result.get("stage") == "production_activation" and result.get("success") is True
                and result.get("database_restored") is False
                and all(result.get(k) == plan[k] for k in ("release_id", "source_commit", "host", "images")),
                "正式切换未确认成功，保留恢复快照")
        require(not os.path.lexists(release / "rehearsal/pgdata") and not os.path.lexists(release / RECEIPT),
                "隔离恢复库仍在或本轮已有收尾记录")
        context = protected_context(registry, DockerRetention())
        live = {c["Name"]: c for c in context["snapshot"]["containers"] if c["Running"]}
        for role, image in plan["images"].items():
            c = live.get("/goodhr-production-" + role + "-1", {})
            require(c.get("Id") == result["containers"][role] and c.get("Image") == image
                    and context["snapshot"]["images"][image]["ReleaseId"] == release.name,
                    "正式容器或镜像发生变化，保留快照")
        targets = [release / name for name in FILES]
        check_references(release, targets, SafetyReader())
        require(all(identity(real_path(p)) == plan["files"][name]["identity"] for p, name in zip(targets, FILES))
                and digest_file(real_path(release / PLAN)) == expected_sha, "临时快照在收尾前变化")
        # 先移除验收快照，切换前快照最后处理。绝不使用清单内提供的任意路径。
        for name in FILES:
            path = real_path(release / name)
            require(identity(path) == plan["files"][name]["identity"], "快照身份变化")
            path.unlink()
        save_json(release / RECEIPT, {"success": True, "host": plan["host"], "release_id": release.name,
                                    "plan_sha256": sha, "result_sha256": result_sha}, exclusive=True)


def main():
    """只接收正式入口已确定的本轮目录和源码，计划摘要由同次激活进程保管。"""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("plan", "finish"))
    parser.add_argument("--release-dir", required=True, type=Path)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--sha256")
    parser.add_argument("--registry", type=Path)
    args = parser.parse_args()
    if args.action == "plan":
        plan = snapshot(args.release_dir, args.commit)
        path = args.release_dir / PLAN
        save_json(path, plan, exclusive=True)
        print(digest_file(path))
    else:
        require(args.sha256 and args.registry, "缺少本轮计划摘要或验收登记")
        finish(args.release_dir, args.commit, args.sha256, args.registry)
        print("本轮临时数据库快照已释放，历史及独立每日备份未改动。")


if __name__ == "__main__":
    main()
