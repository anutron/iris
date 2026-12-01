#!/bin/sh
# Rebuild and restart the installed Iris LaunchAgent from its host checkout.
set -u

if [ "$#" -ne 1 ]; then
	printf 'FAIL: usage: %s <host Iris checkout>\n' "$0" >&2
	exit 2
fi
repo=$1
log_dir="$HOME/.sketch/logs"
umask 077
mkdir -p "$log_dir" || { printf 'FAIL: cannot create %s\n' "$log_dir" >&2; exit 1; }
timestamp=$(date -u '+%Y%m%dT%H%M%SZ') || { printf 'FAIL: cannot get UTC time\n' >&2; exit 1; }
log="$log_dir/iris-rollout-$timestamp.log"
if ! (set -C; : >"$log"); then
	printf 'FAIL: cannot create a new log at %s\n' "$log" >&2
	exit 1
fi

exec 3>&1
exec >>"$log" 2>&1

finish() {
	result=$?
	trap - EXIT
	outcome=FAIL
	[ "$result" -ne 0 ] || outcome=PASS
	printf '%s (exit %s) %s\n' "$outcome" "$result" "$log"
	printf '%s (exit %s) %s\n' "$outcome" "$result" "$log" >&3
	exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

run_step() {
	label=$1
	shift
	printf '\n[%s] %s\n' "$(date -u '+%FT%TZ')" "$label"
	"$@"
	step_result=$?
	printf '[%s] %s exited %s\n' "$(date -u '+%FT%TZ')" "$label" "$step_result"
	return "$step_result"
}

check_checkout() {
	branch=$(git -C "$repo" symbolic-ref --quiet --short HEAD) || return "$?"
	if [ "$branch" != main ]; then
		printf 'Expected main in %s, found %s\n' "$repo" "$branch"
		return 1
	fi
	changes=$(git -C "$repo" status --porcelain --untracked-files=no) || return "$?"
	if [ -n "$changes" ]; then
		printf 'Tracked changes in %s:\n%s\n' "$repo" "$changes"
		return 1
	fi
}

status_pid() {
	status_output=$("$HOME/bin/iris" status 2>&1)
	status_result=$?
	printf '%s\niris status exited %s\n' "$status_output" "$status_result" >&2
	[ "$status_result" -eq 0 ] || return "$status_result"
	printf '%s\n' "$status_output" | sed -n 's/^iris: running (pid \([0-9][0-9]*\))$/\1/p'
}

record_previous_pid() {
	previous_pid=$(status_pid)
}

wait_for_iris() {
	attempt=1
	while [ "$attempt" -le 30 ]; do
		if pid=$(status_pid) && [ -n "$pid" ] && [ "$pid" != "$previous_pid" ]; then
			return 0
		fi
		sleep 1
		attempt=$((attempt + 1))
	done
	printf 'Iris did not report a new running PID within 30 seconds\n'
	return 1
}

printf 'Host Iris checkout: %s\n' "$repo"
run_step 'Check host checkout' check_checkout || exit "$?"
run_step 'git pull --ff-only origin main' git -C "$repo" pull --ff-only origin main || exit "$?"
run_step 'make install-dev' make -C "$repo" install-dev || exit "$?"
run_step 'Check daemon status before restart' record_previous_pid || exit "$?"
operator_id=$(id -u) || exit "$?"
run_step 'launchctl kickstart' launchctl kickstart -k "gui/$operator_id/com.anutron.iris" || exit "$?"
run_step 'Verify restarted Iris daemon' wait_for_iris || exit "$?"
