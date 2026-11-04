"""Long-run (soak) test: runs the controller, uses it like an open web page
would, samples what a leak or a clog would show up in, and reports the trend.

Started by router-emulator.sh, which runs the router's own MIPS build under
QEMU (router-run.sh) against the real USB hardware. Stop it with Ctrl+C (or
SIGINT/SIGTERM); it then stops the controller and prints and saves a report.
"""

import argparse
import csv
import json
import os
import signal
import subprocess
import sys
import time
import urllib.request

ap = argparse.ArgumentParser()
ap.add_argument("--run", required=True, help="the controller command, e.g. ./router-run.sh or ./heating")
ap.add_argument("--config", required=True)
ap.add_argument("--data", required=True)
ap.add_argument("--port", type=int, default=8080)
ap.add_argument("--hours", type=float, default=0, help="stop by itself after this long (0: run until stopped)")
args = ap.parse_args()

base = "http://127.0.0.1:%d" % args.port
stamp = time.strftime("%Y%m%d-%H%M")
outdir = os.path.join(args.data, "soak")
os.makedirs(outdir, exist_ok=True)
csv_path = os.path.join(outdir, "soak-%s.csv" % stamp)
log_path = os.path.join(outdir, "soak-%s.log" % stamp)
report_path = os.path.join(outdir, "soak-%s-report.txt" % stamp)

cmd = args.run.split() + ["-config", args.config, "-data", args.data, "-listen", "127.0.0.1:%d" % args.port]
log = open(log_path, "a")
# router-run.sh ends by exec-ing QEMU, so the child's pid is the controller's.
child = subprocess.Popen(cmd, stdout=log, stderr=subprocess.STDOUT)

stop = False
def on_signal(*_):
    global stop
    stop = True
signal.signal(signal.SIGINT, on_signal)
signal.signal(signal.SIGTERM, on_signal)


def get(path, timeout=20):
    with urllib.request.urlopen(base + path, timeout=timeout) as r:
        return r.read()


def state():
    return json.loads(get("/api/state"))


def rss_kb(pid):
    try:
        for line in open("/proc/%d/status" % pid):
            if line.startswith("VmRSS:"):
                return int(line.split()[1])
    except OSError:
        pass
    return 0


def du(path):
    total = 0
    for root, _, files in os.walk(path):
        if os.path.basename(root) == "soak":
            continue
        for f in files:
            try:
                total += os.path.getsize(os.path.join(root, f))
            except OSError:
                pass
    return total


for _ in range(180):  # building and starting the emulated build takes a while
    if child.poll() is not None or stop:
        break
    try:
        state()
        break
    except Exception:
        time.sleep(1)

fields = ["time", "elapsed_min", "heap_kb", "inuse_kb", "sys_kb", "gc", "goroutines", "files", "host_rss_kb",
          "data_bytes", "sensors_ok", "sensor_errors", "zigbee_ready", "plugs_online", "alarms",
          "api_failures", "api_slowest_ms"]
rows = []
w = csv.DictWriter(open(csv_path, "w", newline="", buffering=1), fieldnames=fields)  # a line at a time: readable mid-run
w.writeheader()
start = time.time()
api_failures, slowest = 0, 0.0
next_state = next_history = next_export = next_sample = next_print = start
print("soak test: %s\n  samples -> %s\n  controller log -> %s\n  Ctrl+C stops it and writes the report"
      % (" ".join(cmd), csv_path, log_path), flush=True)

while not stop:
    now = time.time()
    if child.poll() is not None:
        print("controller exited with code %s" % child.returncode, flush=True)
        break
    if args.hours and now - start >= args.hours * 3600:
        break
    try:  # what an open page asks for
        if now >= next_state:
            t0 = time.time(); s = state(); slowest = max(slowest, time.time() - t0)
            next_state = now + 5
        if now >= next_history:
            t0 = time.time(); get("/api/history?hours=48"); slowest = max(slowest, time.time() - t0)
            next_history = now + 60
        if now >= next_export:
            get("/api/export", timeout=60)
            next_export = now + 600
    except Exception as e:
        api_failures += 1
        print("  API request failed: %s" % e, flush=True)
        time.sleep(2)
        continue
    if now >= next_sample:
        sensors = s.get("sensors") or []
        row = {
            "time": time.strftime("%H:%M:%S"), "elapsed_min": round((now - start) / 60, 1),
            "heap_kb": s["mem"]["heap"] // 1024, "inuse_kb": s["mem"].get("inuse", 0) // 1024,
            "sys_kb": s["mem"]["sys"] // 1024, "gc": s["mem"]["gc"],
            "goroutines": s["mem"]["goroutines"], "files": s["mem"]["files"], "host_rss_kb": rss_kb(child.pid),
            "data_bytes": du(args.data), "sensors_ok": sum(1 for x in sensors if x["ok"]),
            "sensor_errors": sum(x["errors"] for x in sensors), "zigbee_ready": s["zigbee"]["ready"],
            "plugs_online": sum(1 for p in s["zigbee"].get("plugs") or [] if p["online"]),
            "alarms": len(s["alarms"]), "api_failures": api_failures, "api_slowest_ms": int(slowest * 1000),
        }
        rows.append(row)
        w.writerow(row)
        next_sample = now + 30
        if now >= next_print:
            print("  %(time)s  %(elapsed_min)6.1f min  heap %(heap_kb)5d KB  in use %(inuse_kb)5d KB  goroutines %(goroutines)3d"
                  "  files %(files)3d  data %(data_bytes)8d B  sensors ok %(sensors_ok)d  zigbee %(zigbee_ready)s"
                  "  API failures %(api_failures)d" % row, flush=True)
            next_print = now + 600
    time.sleep(1)

if child.poll() is None:
    child.send_signal(signal.SIGTERM)
    try:
        child.wait(20)
    except subprocess.TimeoutExpired:
        child.kill()
crashed = child.returncode not in (0, -signal.SIGTERM, None)


def slope_per_hour(key, rs):
    """Least-squares slope of a column, per hour."""
    xs = [r["elapsed_min"] / 60 for r in rs]
    ys = [float(r[key]) for r in rs]
    n = len(xs)
    if n < 3 or max(xs) - min(xs) < 0.1:
        return 0.0
    mx, my = sum(xs) / n, sum(ys) / n
    den = sum((x - mx) ** 2 for x in xs)
    return sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / den if den else 0.0


warm = [r for r in rows if r["elapsed_min"] >= 15]  # skip start-up and the first history fill
lines = []
hours = (rows[-1]["elapsed_min"] / 60) if rows else 0
lines.append("Soak test report, %s, %.1f hours, %d samples" % (stamp, hours, len(rows)))
lines.append("Command: %s" % " ".join(cmd))
if not rows:
    lines.append("No samples: the controller never answered. See %s" % log_path)
elif len(warm) < 3:
    lines.append("Too short to judge: the first 15 minutes are start-up. Crashed: %s" % ("yes" if crashed else "no"))
else:
    first, last = warm[0], rows[-1]
    lines.append("")
    lines.append("%-12s %10s %10s %10s %12s" % ("", "after 15m", "end", "max", "trend/hour"))
    for key, unit in [("inuse_kb", "KB"), ("sys_kb", "KB"), ("heap_kb", "KB"), ("goroutines", ""), ("files", ""),
                      ("host_rss_kb", "KB"), ("data_bytes", "B")]:
        lines.append("%-12s %10s %10s %10s %+12.1f" % (key, first[key], last[key], max(r[key] for r in warm),
                                                       slope_per_hour(key, warm)))
    lines.append("")
    problems = []
    if crashed:
        problems.append("the controller crashed (exit code %s); see the log" % child.returncode)
    if max(r["goroutines"] for r in warm) - first["goroutines"] > 5:
        problems.append("goroutines keep growing: something is started and never ends")
    if max(r["files"] for r in warm) - first["files"] > 3:
        problems.append("open files keep growing: a file or port is opened and not closed")
    if hours >= 1 and slope_per_hour("inuse_kb", warm) > 256 and last["inuse_kb"] > first["inuse_kb"] + 2048:
        problems.append("memory in use keeps growing")
    if max(r["inuse_kb"] for r in warm) > 16 * 1024:
        problems.append("memory in use went over the router's 16 MB limit")
    if api_failures:
        problems.append("%d web requests failed (slowest %d ms)" % (api_failures, slowest * 1000))
    if not all(r["zigbee_ready"] for r in warm):
        problems.append("the Zigbee stick was not ready for part of the run")
    if min(r["sensors_ok"] for r in warm) < max(r["sensors_ok"] for r in warm):
        problems.append("a sensor dropped out at times")
    errs = last["sensor_errors"] - first["sensor_errors"]
    lines.append("Sensor read errors during the run: %d; slowest web request: %d ms" % (errs, slowest * 1000))
    lines.append("Judge memory by inuse_kb: what the Go runtime holds from the system (sys_kb also counts memory it")
    lines.append("handed back). Host RSS includes QEMU itself.")
    lines.append("")
    if problems:
        lines.append("PROBLEMS:")
        lines += ["  - " + p for p in problems]
    else:
        lines.append("OK: nothing grew without bound, nothing crashed, the stick and sensors stayed up.")
        if hours < 2:
            lines.append("(Leaks show best over several hours; this run was short.)")
report = "\n".join(lines)
print("\n" + report, flush=True)
open(report_path, "w").write(report + "\n")
print("\nreport saved to %s" % report_path)
sys.exit(1 if (rows and crashed) else 0)
