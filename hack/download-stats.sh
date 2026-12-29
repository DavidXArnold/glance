#!/bin/sh
# download-stats.sh records how often each GitHub release asset has been
# downloaded. GitHub keeps only running totals, so a weekly CI schedule runs
# this and commits a dated snapshot to downloads.csv on the download-stats
# branch. traffic.csv keeps GitHub's daily clone and page-view counts, which
# GitHub itself drops after 14 days.
#
# Environment:
#   STATS_REMOTE  git URL to fetch and push the stats branch (required)
#   STATS_BRANCH  branch that holds the CSV files (default: download-stats)
#   GITHUB_REPO   owner/name of the GitHub repository (default: DavidXArnold/glance)
#   GITHUB_TOKEN  optional for release counts; traffic needs push access
#   DRY_RUN=1     commit in a temporary clone but do not push
set -eu

repo=${GITHUB_REPO:-DavidXArnold/glance}
branch=${STATS_BRANCH:-download-stats}
remote=${STATS_REMOTE:?STATS_REMOTE must be set}
api="https://api.github.com/repos/${repo}"
today=$(date -u +%Y-%m-%d)
downloads_header="date,release,asset,downloads"
traffic_header="date,clones,unique_cloners,views,unique_visitors"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

gh_api() {
	if [ -n "${GITHUB_TOKEN:-}" ]; then
		curl -fsS -H "Accept: application/vnd.github+json" \
			-H "Authorization: Bearer ${GITHUB_TOKEN}" "$@"
	else
		curl -fsS -H "Accept: application/vnd.github+json" "$@"
	fi
}

# Read the release counts first, so a GitHub outage changes nothing.
: >"$work/downloads-new.csv"
page=1
while :; do
	gh_api "${api}/releases?per_page=100&page=${page}" >"$work/releases.json"
	[ "$(jq length "$work/releases.json")" -gt 0 ] || break
	jq -r --arg day "$today" '.[] | .tag_name as $tag | .assets[]
		| select(.download_count > 0)
		| [$day, $tag, .name, (.download_count | tostring)] | join(",")' \
		"$work/releases.json" >>"$work/downloads-new.csv"
	page=$((page + 1))
done
if [ ! -s "$work/downloads-new.csv" ]; then
	echo "error: GitHub reported no release downloads for ${repo}" >&2
	exit 1
fi

traffic=yes
if ! gh_api "${api}/traffic/clones" >"$work/clones.json" ||
	! gh_api "${api}/traffic/views" >"$work/views.json"; then
	echo "warning: cannot read GitHub traffic for ${repo} (it needs a token with push access); skipping traffic.csv" >&2
	traffic=no
fi

# Check out the stats branch, or start it.
if git ls-remote --exit-code --heads "$remote" "$branch" >/dev/null 2>&1; then
	git clone --quiet --depth 1 --branch "$branch" "$remote" "$work/stats"
else
	echo "Starting the ${branch} branch"
	git init --quiet "$work/stats"
	git -C "$work/stats" checkout --quiet -b "$branch"
	git -C "$work/stats" remote add origin "$remote"
fi
cd "$work/stats"

if [ ! -f README.md ]; then
	cat >README.md <<'EOF'
# Download statistics

This branch holds data, not code. A weekly CI schedule on `main` runs
`hack/download-stats.sh` and commits here.

- `downloads.csv`: download totals of each GitHub release asset, one row per
  asset per snapshot (`date,release,asset,downloads`). GitHub keeps only
  running totals, so a week's downloads are the difference between two
  snapshots. Assets nobody has downloaded are left out.
- `traffic.csv`: GitHub's daily clones and page views of the repository
  (`date,clones,unique_cloners,views,unique_visitors`). GitHub reports the last
  14 days; each run adds new days and updates the ones already recorded.

The counts include automated downloads: krew-index's CI fetches every archive
when it tests a release (about 2 per archive), and CI pipelines may install
glance repeatedly.
EOF
fi

# Replace a snapshot already taken today, so a rerun does not count twice.
if [ -f downloads.csv ]; then
	grep -v "^${today}," downloads.csv >"$work/downloads-old.csv" || true
else
	echo "$downloads_header" >"$work/downloads-old.csv"
fi
cat "$work/downloads-old.csv" "$work/downloads-new.csv" >downloads.csv

if [ "$traffic" = yes ]; then
	jq -r -n --slurpfile c "$work/clones.json" --slurpfile v "$work/views.json" '
		($c[0].clones | map({key: .timestamp[:10], value: .}) | from_entries) as $clones
		| ($v[0].views | map({key: .timestamp[:10], value: .}) | from_entries) as $views
		| ([$clones, $views] | add | keys[]) as $day
		| [$day, ($clones[$day].count // 0), ($clones[$day].uniques // 0),
			($views[$day].count // 0), ($views[$day].uniques // 0)]
		| map(tostring) | join(",")' >"$work/traffic-new.csv"
	# Keep days GitHub no longer reports; newer counts replace older ones.
	[ -f traffic.csv ] || echo "$traffic_header" >traffic.csv
	{
		echo "$traffic_header"
		{ tail -n +2 traffic.csv; cat "$work/traffic-new.csv"; } |
			awk -F, '{ row[$1] = $0 } END { for (day in row) print row[day] }' | sort
	} >"$work/traffic.csv"
	mv "$work/traffic.csv" traffic.csv
fi

# Archive downloads per release, and the change since the previous snapshot.
previous=$(tail -n +2 downloads.csv | cut -d, -f1 | grep -v "^${today}$" | sort -u | tail -n 1 || true)
echo "Archive downloads per release on ${today} (change since ${previous:-the first snapshot}):"
awk -F, -v today="$today" -v previous="$previous" '
	NR == 1 || $3 !~ /\.(tar\.gz|zip)$/ { next }
	$1 == today { now[$2] += $4 }
	$1 == previous { before[$2] += $4 }
	END { for (r in now) printf "  %-10s %6d  %+d\n", r, now[r], now[r] - before[r] }
' downloads.csv | sort

git add README.md downloads.csv
[ "$traffic" = no ] || git add traffic.csv
if git diff --cached --quiet; then
	echo "No change since the last snapshot"
	exit 0
fi
git -c user.name="${GITLAB_USER_NAME:-glance download stats}" \
	-c user.email="${GITLAB_USER_EMAIL:-download-stats@invalid}" \
	commit --quiet -m "chore: record download counts for ${today}"
if [ "${DRY_RUN:-}" = 1 ]; then
	echo "DRY_RUN=1: not pushing"
	git show --stat HEAD | tail -n +5
	exit 0
fi
git push --quiet -o ci.skip origin "HEAD:${branch}"
echo "Pushed to ${branch}"
