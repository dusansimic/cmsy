#!/bin/sh
# Prints the licence texts of the Go standard library and of each module in the
# cmsy binary. Set GOOS, GOARCH and CGO_ENABLED as for "go build".
set -eu

print() {
  printf '==== %s ====\n\n' "$1"
  cat "$2"
  printf '\n'
}

print "Go standard library ($(go env GOVERSION))" "$(go env GOROOT)/LICENSE"

# One line for each package: module@version, module folder, package folder.
packages=$(go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}@{{.Module.Version}} {{.Module.Dir}} {{.Dir}}{{end}}{{end}}' ./cmd/cmsy)

for module in $(echo "$packages" | cut -d ' ' -f 1 | sort -u); do
  root=$(echo "$packages" | awk -v m="$module" '$1 == m { print $2; exit }')
  # A licence file can be in the folder of a package or in a folder above it, up
  # to the root of the module.
  files=$(
    echo "$packages" | awk -v m="$module" '$1 == m { print $3 }' | while read -r dir; do
      while [ "${#dir}" -ge "${#root}" ]; do
        echo "$dir"
        dir=${dir%/*}
      done
    done | sort -u | while read -r dir; do
      find "$dir" -maxdepth 1 -type f ! -name '*.go' \
        \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \)
    done | sort
  )
  if [ -z "$files" ]; then
    echo "No licence file in the Go module $module" >&2
    exit 1
  fi
  for file in $files; do
    print "$module: ${file#"$root"/}" "$file"
  done
done
