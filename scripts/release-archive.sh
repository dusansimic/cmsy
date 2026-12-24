#!/bin/sh
# Makes cmsy-deploy-VERSION.tar.gz from deploy/: the files that a user needs to
# run that version, without the repository. Then it writes SHA256SUMS of all
# files in OUT.
set -eu
: "${VERSION:?set VERSION, for example 1.2.3}"
cd "$(dirname "$0")/.."
out=${OUT:-dist/release}
mkdir -p "$out"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT TERM
name=cmsy-deploy-$VERSION
dir=$work/$name
mkdir -p "$dir/postgres"

# Only these files: a .env of a developer must not get into the release.
cp deploy/compose.example.yml "$dir/compose.yml"
cp deploy/compose.caddy.yml deploy/.env.example deploy/backup.sh deploy/restore.sh "$dir/"
cp deploy/postgres/*.sql "$dir/postgres/"

# The files of the release run the image of the release.
image=ghcr.io/dusansimic/cmsy
for file in compose.yml .env.example; do
	sed -i "s|$image:latest|$image:$VERSION|g" "$dir/$file"
	grep -q -F "$image:$VERSION" "$dir/$file" || { echo "$file does not name $image:latest." >&2; exit 1; }
done
# Some comments are about the repository: the compose file has another name
# here, and the documents are on GitHub.
sed -i '/^# In the repository/d' "$dir/compose.yml"
docs=https://github.com/dusansimic/cmsy/blob/v$VERSION/docs
sed -i "s|compose\.example\.yml|compose.yml|g; s|docs/\([a-z-]*\.md\)|$docs/\1|g" \
	"$dir"/*.yml "$dir"/*.sh "$dir"/.env.example
if grep -r -n -E "compose\.example|$image:latest|^[[:space:]]+build:" "$dir" >&2; then
	echo "The archive still has parts that need the repository." >&2
	exit 1
fi

chmod 755 "$dir"/*.sh
# The same commit gives the same bytes.
tar --sort=name --owner=0 --group=0 --numeric-owner --mode=u+rwX,go+rX,go-w \
	--mtime="@$(git log -1 --format=%ct)" -C "$work" -cf "$work/$name.tar" "$name"
gzip -9 -n -c "$work/$name.tar" >"$out/$name.tar.gz"

(cd "$out" && rm -f SHA256SUMS && sha256sum -- *.tgz *.tar.gz >"$work/sums" && cp "$work/sums" SHA256SUMS)
echo "$out/$name.tar.gz"
