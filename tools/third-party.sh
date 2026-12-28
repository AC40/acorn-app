#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../server"
{
  echo "Acorn contains the programs below. Each has the license that stands under its name."
  echo; echo "======== The Go programming language"; echo; cat "$(go env GOROOT)/LICENSE"
  for t in linux darwin; do
    GOOS=$t go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/acorn
  done | sort -u | while read -r path version dir; do
    for f in "$dir"/LICENSE*; do
      [[ "$f" == *LOGO* ]] || { echo; echo "======== $path $version, ${f##*/}"; echo; cat "$f"; }
    done
  done
  cat ../tools/third-party-apps.txt
} > ../THIRD-PARTY.txt
grep -c '^========' ../THIRD-PARTY.txt
