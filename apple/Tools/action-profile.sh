#!/bin/zsh
set -e
here="${0:A:h}"; cd "$here/../AcornKit"
name="${1:?part of the name of an action}"; out="/tmp/acorn-profile-${name// /-}"
BENCH_PAUSE_MS=12000 BENCH_ONLY="$name" BENCH_ROUNDS="${2:-20}" .build/release/ActionBench > "$out.txt" 2>&1 &
pid=$!
until grep -q BEGIN "$out.txt"; do sleep 0.05; kill -0 $pid; done
sample $pid "${3:-10}" 1 -mayDie -file "$out.sample" > /dev/null 2>&1
wait $pid || true
grep wait "$out.txt"
python3 "$here/sample-tree.py" "$out.sample" "${4:-specialized static Stage.frame}" 60
