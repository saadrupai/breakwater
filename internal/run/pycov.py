# Breakwater's Python coverage helper. Standard library only.
# Usage: python3 pycov.py OUT.lcov PROJECT_DIR -m pytest|unittest [args...]
# Runs the test module, records executed lines of files under PROJECT_DIR and writes LCOV.
import dis
import os
import runpy
import sys
import threading

out, root, args = sys.argv[1], os.path.abspath(sys.argv[2]), sys.argv[3:]
SKIP = {".venv", "venv", "env", ".tox", "node_modules", "site-packages", "__pycache__", ".git", "build", "dist"}
hits = {}


def ours(path):
    if not path.startswith(root + os.sep):
        return False
    parts = path[len(root) + 1:].split(os.sep)
    return not any(p in SKIP for p in parts[:-1])


if hasattr(sys, "monitoring"):  # Python 3.12+: fast, each line reported once
    mon = sys.monitoring
    TOOL = mon.COVERAGE_ID
    mon.use_tool_id(TOOL, "breakwater")

    def on_line(code, line):
        path = code.co_filename
        if ours(path):
            hits.setdefault(path, set()).add(line)
        return mon.DISABLE

    mon.register_callback(TOOL, mon.events.LINE, on_line)
    mon.set_events(TOOL, mon.events.LINE)
else:
    def tracer(frame, event, arg):
        path = frame.f_code.co_filename
        if not ours(path):
            return None
        if event == "line":
            hits.setdefault(path, set()).add(frame.f_lineno)
        return tracer

    sys.settrace(tracer)
    threading.settrace(tracer)

code = 0
if len(args) < 2 or args[0] != "-m":
    sys.stderr.write("pycov: expected -m MODULE\n")
    sys.exit(2)
module = args[1]
sys.argv = [module] + args[2:]
sys.path.insert(0, os.getcwd())
try:
    runpy.run_module(module, run_name="__main__", alter_sys=True)
except SystemExit as e:
    code = e.code if isinstance(e.code, int) else (0 if e.code is None else 1)
finally:
    if hasattr(sys, "monitoring"):
        sys.monitoring.set_events(sys.monitoring.COVERAGE_ID, 0)
    else:
        sys.settrace(None)


def executable(path):
    try:
        with open(path, encoding="utf-8") as f:
            top = compile(f.read(), path, "exec")
    except Exception:
        return set()
    lines, stack = set(), [top]
    while stack:
        c = stack.pop()
        lines.update(n for _, n in dis.findlinestarts(c) if n)
        stack.extend(k for k in c.co_consts if hasattr(k, "co_code"))
    return lines


with open(out, "w", encoding="utf-8") as f:
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP and not d.startswith(".")]
        for name in filenames:
            if not name.endswith(".py"):
                continue
            path = os.path.join(dirpath, name)
            lines = executable(path)
            if not lines:
                continue
            done = hits.get(path, set())
            f.write("SF:%s\n" % path)
            for n in sorted(lines):
                f.write("DA:%d,%d\n" % (n, 1 if n in done else 0))
            f.write("end_of_record\n")
sys.exit(code)
