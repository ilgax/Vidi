#!/usr/bin/env python3
"""Bounded, host-wide CI disk governor. Public policy contains no health secret."""

import datetime as dt
import fcntl
import http.client
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import socket
import stat
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request

BASE = Path("/var/lib/vidi-runner-maintenance")
CONFIG = Path("/etc/vidi/runner-maintenance.env")
POLICY = Path("/etc/vidi/runner-maintenance.policy")
REGISTRY = Path("/etc/vidi/runner-maintenance.runners")
LIB = Path("/usr/local/lib/vidi")
GIB = 1 << 30
LABEL = "label=vidi.ci.ephemeral=true"
FAMILIES = {"Python": 2, "go": 2, "node": 2, "Java_Zulu_jdk": 1}
VERSION = re.compile(r"^[0-9]+(?:\.[0-9]+){1,3}$")
SAFE_PATH = re.compile(r"^/[A-Za-z0-9/_.-]{0,127}$")
HOST = re.compile(r"^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$")
KEY = re.compile(r"^[A-Za-z0-9_-]{32,256}$")
SETTINGS = {
    "VIDI_RUNNER_HOST_MODE", "VIDI_RUNNER_DISK_PATH", "VIDI_RUNNER_CLEANUP_THRESHOLD",
    "VIDI_RUNNER_WARNING_THRESHOLD", "VIDI_RUNNER_CRITICAL_THRESHOLD", "VIDI_RUNNER_RESOLVE_THRESHOLD",
    "VIDI_RUNNER_CLEANUP_FREE_GIB", "VIDI_RUNNER_WARNING_FREE_GIB", "VIDI_RUNNER_CRITICAL_FREE_GIB",
    "VIDI_RUNNER_ADMISSION_FREE_GIB", "VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB",
    "VIDI_RUNNER_CACHE_MAX_AGE", "VIDI_RUNNER_DIAG_MAX_AGE", "VIDI_RUNNER_TEMP_MAX_AGE",
}


def settings(path):
    if path.is_symlink():
        raise ValueError("Configuration symlink is unsafe")
    info = path.stat()
    if info.st_uid != 0 or info.st_mode & 0o022:
        raise ValueError("Configuration ownership or mode is unsafe")
    if path == CONFIG and info.st_mode & 0o077:
        raise ValueError("Reporting configuration must be private")
    values = {}
    for line in path.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        key, sep, raw = line.partition("=")
        if not sep or not re.fullmatch(r"[A-Z][A-Z0-9_]*", key) or key in values:
            raise ValueError("Invalid maintenance configuration")
        parsed = shlex.split(raw, comments=False)
        if len(parsed) > 1:
            raise ValueError("Invalid maintenance configuration value")
        values[key] = parsed[0] if parsed else ""
    mode = values.get("VIDI_RUNNER_HOST_MODE")
    if mode not in ("dedicated", "shared"):
        raise ValueError("Invalid host mode")
    disk = values.get("VIDI_RUNNER_DISK_PATH", "/")
    if not SAFE_PATH.fullmatch(disk):
        raise ValueError("Invalid filesystem path")
    defaults = {"dedicated": (12, 8, 5, 4), "shared": (15, 10, 7, 5)}[mode]
    numeric = {
        "VIDI_RUNNER_CLEANUP_THRESHOLD": 70, "VIDI_RUNNER_WARNING_THRESHOLD": 80,
        "VIDI_RUNNER_CRITICAL_THRESHOLD": 90, "VIDI_RUNNER_RESOLVE_THRESHOLD": 70,
        "VIDI_RUNNER_CLEANUP_FREE_GIB": defaults[0], "VIDI_RUNNER_WARNING_FREE_GIB": defaults[1],
        "VIDI_RUNNER_CRITICAL_FREE_GIB": defaults[2], "VIDI_RUNNER_ADMISSION_FREE_GIB": defaults[3],
        "VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB": 10,
    }
    for key, default in numeric.items():
        value = values.get(key, str(default))
        if not re.fullmatch(r"(?:0|[1-9][0-9]{0,2})", value):
            raise ValueError("Invalid maintenance threshold")
        values[key] = int(value)
    if not (values["VIDI_RUNNER_RESOLVE_THRESHOLD"] <= values["VIDI_RUNNER_CLEANUP_THRESHOLD"] <
            values["VIDI_RUNNER_WARNING_THRESHOLD"] < values["VIDI_RUNNER_CRITICAL_THRESHOLD"] <= 100):
        raise ValueError("Invalid maintenance threshold ordering")
    if not (values["VIDI_RUNNER_CRITICAL_FREE_GIB"] < values["VIDI_RUNNER_WARNING_FREE_GIB"] <
            values["VIDI_RUNNER_CLEANUP_FREE_GIB"]):
        raise ValueError("Invalid free-space threshold ordering")
    for key, default in (("VIDI_RUNNER_CACHE_MAX_AGE", "72h"),
                         ("VIDI_RUNNER_DIAG_MAX_AGE", "336h"), ("VIDI_RUNNER_TEMP_MAX_AGE", "24h")):
        value = values.get(key, default)
        if not re.fullmatch(r"[1-9][0-9]{0,4}h", value):
            raise ValueError("Invalid cleanup age")
        values[key] = value
    values["VIDI_RUNNER_DISK_PATH"] = disk
    return values


def public_policy(config):
    content = "".join(f"{key}={config[key]}\n" for key in sorted(SETTINGS) if key in config)
    temp = POLICY.with_name(POLICY.name + f".{os.getpid()}.tmp")
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o644)
    try:
        with os.fdopen(fd, "w") as out:
            # The service runs with UMask=0077, which would make the policy
            # 0600 and unreadable by the unprivileged start hook.
            os.fchmod(out.fileno(), 0o644)
            out.write(content)
            out.flush()
            os.fsync(out.fileno())
        os.replace(temp, POLICY)
    finally:
        temp.unlink(missing_ok=True)


def roots():
    if REGISTRY.is_symlink():
        raise ValueError("Runner registry symlink is unsafe")
    info = REGISTRY.stat()
    if info.st_uid != 0 or info.st_mode & 0o022:
        raise ValueError("Runner registry ownership or mode is unsafe")
    lines = REGISTRY.read_text().splitlines()
    if not lines or len(lines) > 64 or len(set(lines)) != len(lines):
        raise ValueError("Invalid runner registry")
    result = []
    for line in lines:
        root = Path(line)
        if not root.is_absolute() or not SAFE_PATH.fullmatch(line) or root.resolve(strict=True) != root:
            raise ValueError("Unsafe runner root")
        if not (root / ".runner").is_file() or not (root / "bin/Runner.Listener").is_file():
            raise ValueError("Unconfigured runner root")
        env = root / ".env"
        if env.is_symlink():
            raise ValueError("Runner environment symlink is unsafe")
        entries = env.read_text().splitlines()
        for key, script in (("ACTIONS_RUNNER_HOOK_JOB_STARTED", "runner-job-start.sh"),
                            ("ACTIONS_RUNNER_HOOK_JOB_COMPLETED", "runner-job-completed.sh")):
            if [s for s in entries if s.startswith(key + "=")] != [f"{key}=/usr/local/lib/vidi/{script}"]:
                raise ValueError("Runner hook is missing or changed")
        result.append(root)
    return result


def workers():
    count = 0
    for entry in Path("/proc").iterdir():
        if not entry.name.isdecimal():
            continue
        try:
            if (entry / "comm").read_text().strip() == "Runner.Worker":
                count += 1
        except FileNotFoundError:
            continue
        except PermissionError as exc:
            raise ValueError("Worker scan unavailable") from exc
    return count


def guard_status():
    try:
        result = subprocess.run([sys.executable, str(LIB / "runner-job-guard.py")],
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
        return result.returncode if result.returncode in (0, 1) else 2
    except (OSError, subprocess.SubprocessError):
        return 2


def disk(config):
    result = subprocess.run(["df", "--block-size=1", "--output=size,used,avail,pcent", "--",
                             config["VIDI_RUNNER_DISK_PATH"]], capture_output=True, text=True, timeout=15, check=True)
    parts = result.stdout.splitlines()[-1].split()
    if len(parts) != 4 or not all(re.fullmatch(r"-?[0-9]+", x) for x in parts[:3]) or not re.fullmatch(r"[0-9]+%", parts[3]):
        raise ValueError("Filesystem measurement unavailable")
    total, used, free = map(int, parts[:3])
    percent = min(100, int(parts[3][:-1]))
    if total <= 0 or used < 0 or used > total or free > total - used:
        raise ValueError("Filesystem measurement unavailable")
    return total, used, max(0, free), percent


def level(config, sample):
    free, percent = sample[2], sample[3]
    mode = config["VIDI_RUNNER_HOST_MODE"]
    limits = (("critical", "VIDI_RUNNER_CRITICAL_THRESHOLD", "VIDI_RUNNER_CRITICAL_FREE_GIB"),
              ("pressure", "VIDI_RUNNER_WARNING_THRESHOLD", "VIDI_RUNNER_WARNING_FREE_GIB"),
              ("routine", "VIDI_RUNNER_CLEANUP_THRESHOLD", "VIDI_RUNNER_CLEANUP_FREE_GIB"))
    for name, pct, gib in limits:
        if percent >= config[pct] or free < config[gib] * GIB:
            return name
    return "none"


def open_runner_dir(root, *components):
    """Pin each component to an inode and reject symlinks during traversal."""
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    fd = os.open(root, flags)
    try:
        for component in components:
            if not re.fullmatch(r"[A-Za-z0-9_.-]+", component) or component in (".", ".."):
                raise ValueError("Unsafe runner-owned path component")
            next_fd = os.open(component, flags, dir_fd=fd)
            os.close(fd)
            fd = next_fd
        return fd
    except BaseException:
        os.close(fd)
        raise


def measure(paths):
    total = 0
    try:
        for path in paths:
            if path.is_symlink() or not path.is_dir():
                return None, "unavailable"
            result = subprocess.run(["du", "-sx", "--block-size=1", "--", str(path)],
                                    capture_output=True, text=True, timeout=45, check=True)
            value = result.stdout.split()[0]
            if not value.isdecimal():
                return None, "unavailable"
            total += int(value)
        return (total, "measured") if total <= 1 << 60 else (None, "unavailable")
    except (OSError, ValueError, subprocess.SubprocessError):
        return None, "unavailable"


def remove_old_entries(directory, hours):
    if directory.is_symlink() or not directory.is_dir():
        return False
    fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        return remove_old_entries_fd(fd, hours)
    finally:
        os.close(fd)


def remove_old_entries_fd(fd, hours, allow_dirs=True):
    cutoff = dt.datetime.now().timestamp() - hours * 3600
    try:
        for name in os.listdir(fd):
            info = os.stat(name, dir_fd=fd, follow_symlinks=False)
            if stat.S_ISLNK(info.st_mode) or info.st_mtime >= cutoff:
                continue
            if stat.S_ISDIR(info.st_mode) and allow_dirs:
                shutil.rmtree(name, dir_fd=fd)
            elif stat.S_ISREG(info.st_mode):
                os.unlink(name, dir_fd=fd)
        return True
    except OSError:
        return False


def trim_tools(root, tier):
    try:
        tool_fd = open_runner_dir(root, "_work", "_tool")
    except FileNotFoundError:
        return True
    try:
        for family, keep_at_pressure in FAMILIES.items():
            try:
                family_fd = os.open(family, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=tool_fd)
            except FileNotFoundError:
                continue
            try:
                versions = []
                for entry in os.scandir(family_fd):
                    if not entry.is_dir(follow_symlinks=False) or not VERSION.fullmatch(entry.name):
                        continue
                    version_fd = os.open(entry.name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=family_fd)
                    try:
                        entries = list(os.scandir(version_fd))
                        arch = [e for e in entries if e.is_dir(follow_symlinks=False) and re.fullmatch(r"[A-Za-z0-9_]+", e.name)]
                        markers = [e for e in entries if e.is_file(follow_symlinks=False) and e.name.endswith(".complete")]
                        if arch and len(entries) == len(arch) + len(markers) and {a.name + ".complete" for a in arch} == {m.name for m in markers}:
                            versions.append(entry.name)
                    finally:
                        os.close(version_fd)
                versions.sort(key=lambda name: tuple(map(int, name.split("."))), reverse=True)
                keep = 1 if tier == "critical" else keep_at_pressure
                for old in versions[keep:]:
                    shutil.rmtree(old, dir_fd=family_fd)
            finally:
                os.close(family_fd)
        return True
    finally:
        os.close(tool_fd)


def docker_prune(config, tier):
    mode = config["VIDI_RUNNER_HOST_MODE"]
    commands = []
    if mode == "dedicated":
        age = [] if tier == "critical" else ["--filter", "until=" + ("24h" if tier == "pressure" else config["VIDI_RUNNER_CACHE_MAX_AGE"])]
        for kind, flag in (("builder", "-af"), ("image", "-af"), ("container", "-f"), ("network", "-f")):
            commands.append(["docker", kind, "prune", flag, *age])
    else:
        for kind, flag in (("image", "-af"), ("container", "-f"), ("network", "-f")):
            commands.append(["docker", kind, "prune", flag, "--filter", LABEL])
    commands.append(["docker", "volume", "prune", "-f", "--all", "--filter", LABEL])
    succeeded = True
    for command in commands:
        try:
            # Never time out prune: daemon-side deletion could outlive the lock.
            subprocess.run(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
        except (OSError, subprocess.CalledProcessError):
            succeeded = False
            print("Runner cleanup operation failed", file=sys.stderr)
    return succeeded


def clean(config, tier, registered):
    success = docker_prune(config, tier)
    for root in registered:
        try:
            for components, age_key in ((('_work', '_temp'), 'VIDI_RUNNER_TEMP_MAX_AGE'),
                                        (('_diag',), 'VIDI_RUNNER_DIAG_MAX_AGE')):
                try:
                    directory_fd = open_runner_dir(root, *components)
                except FileNotFoundError:
                    continue
                try:
                    success = remove_old_entries_fd(directory_fd, int(config[age_key][:-1]),
                                                    allow_dirs=components != ('_diag',)) and success
                finally:
                    os.close(directory_fd)
            if tier in ("pressure", "critical"):
                success = trim_tools(root, tier) and success
        except (OSError, ValueError):
            success = False
    if config["VIDI_RUNNER_HOST_MODE"] == "dedicated" and os.geteuid() == 0:
        try:
            subprocess.run(["journalctl", "--vacuum-size=500M"], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL, check=True)
        except (OSError, subprocess.CalledProcessError):
            success = False
    return success


def locked(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError("Maintenance lock is missing or unsafe")
    info = path.stat()
    expected = 0o600 if path.name == "maintenance.lock" else 0o644
    if info.st_uid != 0 or stat.S_IMODE(info.st_mode) != expected or info.st_nlink != 1:
        raise ValueError("Maintenance lock ownership or mode is unsafe")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    fcntl.flock(fd, fcntl.LOCK_EX)
    return fd


def diagnostics(registered):
    work = measure([root / "_work" for root in registered])
    tool = measure([root / "_work/_tool" for root in registered])
    update = measure([root / "_work/_update" for root in registered])
    diag = measure([root / "_diag" for root in registered])
    journal = measure([p for p in (Path("/var/log/journal"), Path("/run/log/journal")) if p.exists()])
    if journal == (0, "measured") and not any(p.exists() for p in (Path("/var/log/journal"), Path("/run/log/journal"))):
        journal = (None, "unavailable")
    docker_total, docker_reclaimable = docker_usage()
    return {"runner_work": work, "runner_toolcache": tool, "runner_update": update,
            "runner_diag": diag, "docker_total": docker_total,
            "docker_reclaimable": docker_reclaimable, "journal": journal}


def docker_usage():
    """Read numeric Engine /system/df fields; never parse human CLI output."""
    unavailable = ((None, "unavailable"), (None, "unavailable"))
    class UnixConnection(http.client.HTTPConnection):
        def connect(self):
            self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            self.sock.settimeout(5)
            self.sock.connect("/var/run/docker.sock")
    try:
        conn = UnixConnection("localhost", timeout=5)
        conn.request("GET", "/system/df")
        response = conn.getresponse()
        if response.status != 200:
            return unavailable
        raw = response.read(2 * 1024 * 1024 + 1)
        conn.close()
        if len(raw) > 2 * 1024 * 1024:
            return unavailable
        data = json.loads(raw)
        if not isinstance(data, dict) or any(not isinstance(data.get(key), list) for key in ("Images", "Containers", "Volumes", "BuildCache")):
            return unavailable
        total = reclaimable = 0
        for item in data.get("Images", []):
            size = item["Size"]
            total += size
            if item.get("Containers") == 0: reclaimable += size
        for item in data.get("Containers", []):
            size = item["SizeRw"]
            total += size
            if item.get("State") not in ("running", "paused", "restarting"): reclaimable += size
        for item in data.get("Volumes", []):
            usage = item["UsageData"]
            size = usage["Size"]
            total += size
            if usage.get("RefCount") == 0: reclaimable += size
        for item in data.get("BuildCache", []):
            size = item["Size"]
            total += size
            if not item.get("InUse"): reclaimable += size
        if not all(isinstance(x, int) and 0 <= x <= 1 << 60 for x in (total, reclaimable)):
            return unavailable
        return (total, "measured"), (reclaimable, "measured")
    except (OSError, ValueError, KeyError, TypeError, http.client.HTTPException):
        return unavailable


def report(config, sample, before, tier, status, registered):
    url, key = config.get("VIDI_RUNNER_HEALTH_URL", ""), config.get("VIDI_RUNNER_HEALTH_KEY", "")
    if not url and not key:
        print("Runner health reporting is not configured")
        return
    try:
        parsed = urllib.parse.urlsplit(url)
        if parsed.scheme != "https" or not parsed.hostname or parsed.username or parsed.password or parsed.query or parsed.fragment or not KEY.fullmatch(key):
            raise ValueError("Invalid reporting configuration")
        name = config.get("VIDI_RUNNER_NAME", "")
        if not name or len(name) > 80:
            raise ValueError("Invalid reporting identity")
        metrics = diagnostics(registered)
        data = {"schema_version": 2, "host_mode": config["VIDI_RUNNER_HOST_MODE"],
                "registered_runner_count": len(registered), "runner_name": name,
                "hostname": socket.gethostname(), "filesystem": config["VIDI_RUNNER_DISK_PATH"],
                "total_bytes": sample[0], "used_bytes": sample[1], "free_bytes": sample[2],
                "used_percent": sample[3], "cleanup_level": tier, "cleanup_attempted": tier != "none",
                "cleanup_succeeded": status == "succeeded", "cleanup_status": status,
                "free_bytes_before_cleanup": before, "free_bytes_after_cleanup": sample[2],
                "cleanup_reclaimed_bytes": max(0, sample[2] - before) if tier != "none" else 0,
                "observed_at": dt.datetime.now(dt.timezone.utc).isoformat()}
        for name, (value, state) in metrics.items():
            data[name + "_bytes"] = value
            data[name + "_status"] = state
        class NoRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, request, fp, code, msg, headers, newurl):
                return None
        request = urllib.request.Request(url, data=json.dumps(data, separators=(",", ":")).encode(), method="POST",
                                         headers={"Authorization": "Bearer " + key, "Content-Type": "application/json"})
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with opener.open(request, timeout=15) as response:
            if response.status != 200:
                raise ValueError("Reporting unavailable")
        print("Runner health observation accepted")
    except (OSError, ValueError, urllib.error.URLError):
        print("Runner health reporting failed; local maintenance completed")


def timer():
    config = settings(CONFIG)
    registered = roots()
    singleton = BASE / "maintenance.lock"
    if singleton.is_symlink() or not singleton.is_file():
        raise ValueError("Maintenance singleton lock unsafe")
    singleton_info = singleton.stat()
    if singleton_info.st_uid != 0 or stat.S_IMODE(singleton_info.st_mode) != 0o600 or singleton_info.st_nlink != 1:
        raise ValueError("Maintenance singleton lock unsafe")
    fd = os.open(singleton, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            print("Runner maintenance already running; skipped")
            return
        policy_gate = locked(BASE / "host.lock")
        try:
            public_policy(config)
        finally:
            os.close(policy_gate)
        sample = disk(config)
        before = sample[2]
        tier, status = "none", "not_needed"
        if level(config, sample) != "none":
            gate = locked(BASE / "host.lock")
            try:
                sample = disk(config)
                before = sample[2]
                tier = level(config, sample)
                if tier != "none":
                    guard = guard_status()
                    if guard:
                        tier, status = "none", "job_active"
                        if guard != 1: status = "guard_unavailable"
                    else:
                        status = "succeeded" if clean(config, tier, registered) else "failed"
                    sample = disk(config)
            finally:
                os.close(gate)
        print(f"Runner disk state={level(config, sample)} used_percent={sample[3]} cleanup={tier} cleanup_status={status}")
        report(config, sample, before, tier, status, registered)
    finally:
        os.close(fd)


def admit():
    config = settings(POLICY)
    registered = roots()
    gate = locked(BASE / "host.lock")
    try:
        sample = disk(config)
        active = workers()
        if active < 1:
            raise ValueError("Current runner worker was not found")
        if active > 1:
            if sample[2] < config["VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB"] * GIB:
                raise ValueError("Runner admission blocked: concurrent job, free space below configured floor")
            if sample[2] < config["VIDI_RUNNER_ADMISSION_FREE_GIB"] * GIB:
                raise ValueError("Runner admission blocked: disk below hard free-space floor")
            return
        tier = level(config, sample)
        if tier != "none":
            for step in ("routine", "pressure", "critical")[("routine", "pressure", "critical").index(tier):]:
                clean(config, step, registered)
                sample = disk(config)
                if sample[2] >= 10 * GIB:
                    break
        if sample[2] < config["VIDI_RUNNER_ADMISSION_FREE_GIB"] * GIB:
            raise ValueError("Runner admission blocked: disk below hard free-space floor")
        print("Runner admission passed")
    finally:
        os.close(gate)


def complete():
    registered = roots()
    gate = locked(BASE / "host.lock")
    try:
        temporary = os.environ.get("RUNNER_TEMP", "")
        workspace = os.environ.get("GITHUB_WORKSPACE", "")
        repository = os.environ.get("GITHUB_REPOSITORY", "")
        for root in registered:
            work = root / "_work"
            if temporary and Path(temporary) == work / "_temp":
                temp_fd = open_runner_dir(root, "_work", "_temp")
                try:
                    for name in os.listdir(temp_fd):
                        info = os.stat(name, dir_fd=temp_fd, follow_symlinks=False)
                        if stat.S_ISDIR(info.st_mode):
                            shutil.rmtree(name, dir_fd=temp_fd)
                        elif stat.S_ISREG(info.st_mode) or stat.S_ISLNK(info.st_mode):
                            os.unlink(name, dir_fd=temp_fd)
                finally:
                    os.close(temp_fd)
            repo_name = repository.split("/")[-1]
            if (workspace and re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repository)
                    and Path(workspace) == work / repo_name / repo_name):
                checkout_fd = open_runner_dir(root, "_work", repo_name, repo_name)
                try:
                    git_fd = os.open(".git", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=checkout_fd)
                    os.close(git_fd)
                    in_checkout = subprocess.run(["git", "rev-parse", "--show-prefix"],
                                                 preexec_fn=lambda: os.fchdir(checkout_fd),
                                                 pass_fds=(checkout_fd,),
                                                 stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                                 timeout=10, check=True).stdout.strip()
                    if in_checkout == b"":
                        subprocess.run(["git", "clean", "-ffdx"],
                                       preexec_fn=lambda: os.fchdir(checkout_fd),
                                       pass_fds=(checkout_fd,),
                                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                       timeout=120, check=True)
                finally:
                    os.close(checkout_fd)
    finally:
        os.close(gate)


def doctor():
    issues = []
    print("Vidi Runner Maintenance V2")
    try:
        config = settings(CONFIG)
        print("Host mode:", config["VIDI_RUNNER_HOST_MODE"])
        sample = disk(config)
        print(f"Disk: {sample[3]}%  Free: {sample[2] / GIB:.1f} GiB  State: {level(config, sample)}")
        registered = roots()
        policy = settings(POLICY)
        if any(policy.get(key) != config.get(key) for key in SETTINGS):
            issues.append("admission policy mismatch")
        print("Registered runners:", len(registered))
        for root in registered:
            print(root, "start hook OK; completed hook OK")
        for script in ("runner-maintenance.sh", "runner-maintenance-v2.py", "runner-job-start.sh", "runner-job-completed.sh", "runner-job-guard.py"):
            if not (LIB / script).is_file() or not os.access(LIB / script, os.X_OK): issues.append("runtime missing")
        for name, mode in (("maintenance.lock", 0o600), ("host.lock", 0o644)):
            path = BASE / name
            if path.is_symlink() or not path.is_file() or path.stat().st_uid != 0 or path.stat().st_nlink != 1 or stat.S_IMODE(path.stat().st_mode) != mode:
                issues.append("unsafe lock")
        status = subprocess.run(["systemctl", "is-enabled", "vidi-runner-maintenance.timer"], capture_output=True, timeout=10)
        active = subprocess.run(["systemctl", "is-active", "vidi-runner-maintenance.timer"], capture_output=True, timeout=10)
        print("Timer:", "enabled/active" if status.returncode == active.returncode == 0 else "missing or inactive")
        if status.returncode or active.returncode: issues.append("timer inactive")
        docker = subprocess.run(["docker", "info", "--format", "{{.ServerVersion}}"], capture_output=True, timeout=15)
        print("Docker:", "OK" if docker.returncode == 0 else "unavailable")
        if docker.returncode: issues.append("Docker unavailable")
        print("Health reporting:", "configured" if config.get("VIDI_RUNNER_HEALTH_URL") and config.get("VIDI_RUNNER_HEALTH_KEY") else "not configured")
        for name, (value, status) in diagnostics(registered).items():
            print(f"{name}: {value if status == 'measured' else 'unavailable'}")
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        issues.append(str(exc))
    print("Result:", "HEALTHY" if not issues else "UNSAFE: " + ", ".join(sorted(set(issues))))
    return 0 if not issues else 1


def main():
    try:
        action = sys.argv[1] if len(sys.argv) == 2 else ""
        if action == "timer": timer()
        elif action == "admit": admit()
        elif action == "complete": complete()
        elif action == "doctor": return doctor()
        else: return 64
        return 0
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        print(str(exc) if str(exc).startswith("Runner admission blocked") else "Runner maintenance safety check failed", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
