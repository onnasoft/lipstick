#!/bin/sh
# Publish a release by pushing a tag. The release workflow (.github/workflows/release.yml)
# builds and publishes every pushed v* tag, and it stamps the tag name into the binaries.
#
#   ./deploy.sh                     same version, new revision: v0.2.8 -> v0.2.8-1, then v0.2.8-2...
#   ./deploy.sh --bump patch        new version from the latest one: v0.2.8 -> v0.2.9
#   ./deploy.sh --bump minor        v0.2.8 -> v0.3.0
#   ./deploy.sh --bump major        v0.2.8 -> v1.0.0
#   ./deploy.sh --version v0.3.0    the exact version given
#
# Options:
#   --remote NAME    remote to push to (default: origin)
#   -n, --dry-run    check everything and print the tag, but push nothing
#   -h, --help       this text
#
# The tag is created on HEAD. HEAD must be committed and already pushed to the remote, so the
# release is built from code that others can see. Nothing is built here: the workflow does it.

set -eu

remote=origin
bump=""
version=""
dry=0

die() { echo "deploy: $*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: ./deploy.sh [--bump patch|minor|major | --version vX.Y.Z[-suffix]] [--remote NAME] [-n]

With no version option, the tag is the latest version with the next revision number.
EOF
}

while [ $# -gt 0 ]; do
  case $1 in
    --bump) bump=${2:-}; shift 2 ;;
    --version) version=${2:-}; shift 2 ;;
    --remote) remote=${2:-}; shift 2 ;;
    -n|--dry-run) dry=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; die "unknown argument: $1" ;;
  esac
done

if [ -n "$bump" ] && [ -n "$version" ]; then die "use --bump or --version, not both"; fi

git rev-parse --git-dir >/dev/null 2>&1 || die "not inside a git repository"

# Only the stable versions count as the base: v0.2.8, not v0.2.8-1 or v0.0.5-alpha.
latest=$(git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1 || true)

if [ -n "$bump" ]; then
  [ -n "$latest" ] || die "no release yet; use --version"
  core=${latest#v}
  major=${core%%.*}
  rest=${core#*.}
  minor=${rest%%.*}
  patch=${rest#*.}
  case $bump in
    patch) patch=$((patch + 1)) ;;
    minor) minor=$((minor + 1)); patch=0 ;;
    major) major=$((major + 1)); minor=0; patch=0 ;;
    *) die "--bump takes patch, minor or major" ;;
  esac
  tag="v$major.$minor.$patch"
elif [ -n "$version" ]; then
  printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([.+-][0-9A-Za-z.+-]*)?$' \
    || die "not a release tag: $version (expected something like v0.3.0)"
  tag=$version
else
  [ -n "$latest" ] || die "no release yet; use --version"
  n=1
  while git rev-parse -q --verify "refs/tags/$latest-$n" >/dev/null; do n=$((n + 1)); done
  tag="$latest-$n"
fi

# The working tree must match a commit that is on the remote.
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  die "uncommitted changes; commit them first"
fi
git remote get-url "$remote" >/dev/null 2>&1 || die "no remote named $remote"
git fetch -q --tags "$remote" || die "could not fetch from $remote"
if ! git branch -r --contains HEAD | grep -q "^ *$remote/"; then
  die "HEAD is not pushed to $remote; push your commits first"
fi

# The tag must be new, both here and on the remote.
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null \
  || [ -n "$(git ls-remote --tags "$remote" "refs/tags/$tag")" ]; then
  die "tag $tag already exists"
fi

commit=$(git rev-parse --short HEAD)
echo "Release $tag at $commit, pushed to $remote."

if [ "$dry" -eq 1 ]; then
  echo "Dry run: nothing was tagged or pushed."
  exit 0
fi

git tag -a "$tag" -m "Release $tag" HEAD
git push "$remote" "refs/tags/$tag"
echo "Pushed $tag. The release workflow builds and publishes it; follow it in the Actions tab."
