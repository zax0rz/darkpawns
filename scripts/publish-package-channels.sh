#!/bin/bash
# Publish the package-manager channels AFTER the GitHub release is live, so
# no formula, manifest or bucket entry ever points at a download URL that
# 404s. GoReleaser generates every file into dist/ (skip_upload: true); this
# script is the only thing that pushes them:
#
#   Homebrew  darkpawns/homebrew-packages      Formula/darkpawns.rb     (default branch)
#   Scoop     darkpawns/scoop-packages      darkpawns.json           (default branch)
#   winget    darkpawns/winget-pkgs       manifests/**             (branch = the tag)
#             and then the pull request to microsoft/winget-pkgs,
#             unless one of ours is still open there.
#
# Idempotent: file updates carry the current blob sha; the winget branch is
# created from the fork's default branch only when missing; an open PR is
# reused. Requires GH_TOKEN with contents/pull-requests rights on the three
# repositories, and RELEASE_TAG set.
set -euo pipefail

tag="${RELEASE_TAG:?RELEASE_TAG must be set}"
version="${tag#v}"

# put_file <owner> <repo> <path-in-repo> <branch-or-empty> <local-file> <message>
put_file() {
  local owner="$1" repo="$2" path="$3" branch="$4" file="$5" message="$6" sha=""
  if [ -n "$branch" ]; then
    sha=$(gh api "repos/$owner/$repo/contents/$path?ref=$branch" --jq .sha 2>/dev/null || true)
  else
    sha=$(gh api "repos/$owner/$repo/contents/$path" --jq .sha 2>/dev/null || true)
  fi
  local content
  content=$(base64 -w0 "$file")
  local payload
  # Match the release role in .goreleaser.yaml for the two feeds we own.
  payload=$(jq -n --arg message "$message" --arg content "$content" \
    --arg branch "$branch" --arg sha "$sha" --arg target "$owner/$repo" \
    --arg name "darkpawns-release" --arg email "release@darkpawns.org" \
    '{message: $message, content: $content}
     | if $branch != "" then . + {branch: $branch} else . end
     | if $sha != "" then . + {sha: $sha} else . end
     | if $target == "darkpawns/homebrew-packages" or $target == "darkpawns/scoop-packages"
       then {name: $name, email: $email} as $identity
         | . + {author: $identity, committer: $identity}
       else . end')
  gh api -X PUT "repos/$owner/$repo/contents/$path" --input - <<<"$payload" >/dev/null
  echo "channels: pushed $owner/$repo/$path${branch:+ @ $branch}"
}

# --- Homebrew -------------------------------------------------------------
put_file darkpawns homebrew-packages "Formula/darkpawns.rb" "" \
  "dist/homebrew/Formula/darkpawns.rb" \
  "darkpawns $version"

# --- Scoop ----------------------------------------------------------------
put_file darkpawns scoop-packages "darkpawns.json" "" \
  "dist/scoop/darkpawns.json" \
  "darkpawns $version"

# --- winget: manifests on a versioned branch, then the pull request -------
fork=darkpawns/winget-pkgs
head_branch=$(gh api "repos/$fork" --jq .default_branch)
if ! gh api "repos/$fork/git/ref/heads/$tag" >/dev/null 2>&1; then
  head_sha=$(gh api "repos/$fork/git/ref/heads/$head_branch" --jq .object.sha)
  gh api "repos/$fork/git/refs" -f "ref=refs/heads/$tag" -f "sha=$head_sha" >/dev/null
  echo "channels: created winget branch $tag from $head_branch"
fi
while IFS= read -r manifest; do
  rel="${manifest#dist/winget/}"
  put_file darkpawns winget-pkgs "$rel" "$tag" "$manifest" "darkpawns $version"
done < <(find dist/winget -type f | sort)

# The lookups below fail the script when GitHub does, so the workflow retries
# instead of taking an error for "nothing is open" or "not accepted yet".
#
# gh pr create takes OWNER:BRANCH, but gh pr list matches the branch name only
# and silently finds nothing for OWNER:BRANCH, so filter by owner here.
upstream=microsoft/winget-pkgs
package=DarkPawns.DarkPawns
existing=$(gh pr list --repo "$upstream" --head "$tag" --state open \
  --json url,headRepositoryOwner \
  --jq '[.[] | select(.headRepositoryOwner.login == "darkpawns")][0].url // empty')
if [ -n "$existing" ]; then
  echo "channels: winget pull request already open: $existing"
  exit 0
fi

# Microsoft reviews a submission by hand, and one package needs only one open
# pull request: a second one per release makes duplicates for the reviewers.
waiting=$(gh pr list --repo "$upstream" --state open --limit 100 \
  --search "\"$package\" in:title" \
  --json url,headRefName,headRepositoryOwner \
  --jq '[.[] | select(.headRepositoryOwner.login == "darkpawns") | "\(.headRefName) \(.url)"] | join(", ")')
if [ -n "$waiting" ]; then
  notice="No winget pull request opened for $tag: $package already has one open ($waiting). The manifests are on $fork branch $tag; see docs/publishing-releases.md to submit them."
  echo "::warning title=winget $tag not submitted::$notice"
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    echo "**Warning:** $notice" >> "$GITHUB_STEP_SUMMARY"
  fi
  exit 0
fi

# The package is new until its folder is on master. Only a 404 says that.
kind="Update"
first_note=""
if ! lookup=$(gh api --silent "repos/$upstream/contents/manifests/d/DarkPawns/DarkPawns?ref=master" 2>&1); then
  case "$lookup" in
    *"(HTTP 404)"*) ;;
    *)
      echo "channels: cannot tell whether $upstream has $package: $lookup" >&2
      exit 1
      ;;
  esac
  kind="New Package"
  first_note="

This is the first submission of this package identifier; happy to answer
anything during review."
fi
url_base="https://github.com/zax0rz/darkpawns/releases/download/${tag}"
gh pr create \
  --repo "$upstream" \
  --base master \
  --head "darkpawns:${tag}" \
  --title "$kind: $package version $version" \
  --body "#### Dark Pawns $tag

Automated manifest submission for $package.

- Installer: \`${url_base}/\` (portable zip, SHA-256 pinned in the manifest)
- Publisher: Dark Pawns - https://darkpawns.org
- License: non-standard (MIT for original code plus CircleMUD/DikuMUD
  heritage) - https://github.com/zax0rz/darkpawns/blob/main/LICENSE${first_note}"
