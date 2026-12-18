"use strict";

async function head(sh, dir) {
  const res = await sh.must("git", ["-C", dir, "rev-parse", "--verify", "HEAD"]);
  return res.stdout;
}

async function branch(sh, dir) {
  const res = await sh("git", ["-C", dir, "symbolic-ref", "-q", "HEAD"]);
  if (res.exitCode === 1) {
    return null;
  }
  if (res.exitCode !== 0) {
    throw new Error(`git symbolic-ref in ${dir} failed (exit ${res.exitCode}): ${res.stderr}`);
  }
  const ref = res.stdout;
  return ref.startsWith("refs/heads/") ? ref.slice("refs/heads/".length) : ref;
}

async function checkWorktree(sh, dir, main, expectedBranch) {
  const inside = await sh.must("git", ["-C", dir, "rev-parse", "--is-inside-work-tree"]);
  if (inside.stdout !== "true") {
    throw new Error(`${dir} is not inside a git working tree`);
  }
  const prefix = await sh.must("git", ["-C", dir, "rev-parse", "--show-prefix"]);
  if (prefix.stdout !== "") {
    throw new Error(`${dir} is not a git worktree root (prefix: ${prefix.stdout})`);
  }
  const dirCommon = (await sh.must("git", ["-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir"])).stdout;
  const mainCommon = (await sh.must("git", ["-C", main, "rev-parse", "--path-format=absolute", "--git-common-dir"])).stdout;
  if (dirCommon !== mainCommon) {
    throw new Error(`worktree ${dir} belongs to ${dirCommon}, not ${main} (${mainCommon})`);
  }
  const curBranch = await branch(sh, dir);
  if (curBranch === null) {
    throw new Error(`worktree ${dir} has a detached HEAD, not ${expectedBranch}`);
  }
  if (curBranch !== expectedBranch) {
    throw new Error(`worktree ${dir} is on ${curBranch}, not ${expectedBranch}`);
  }
}

async function verifyCommit(sh, task, dir) {
  const cur = await head(sh, dir);
  const prev = task.get("verified_commit");
  if (prev && prev !== cur) {
    throw new Error(`HEAD ${cur} does not match verified commit ${prev}`);
  }
  if (!prev) {
    task.set("verified_commit", cur);
  }
  return cur;
}

function clearVerified(task) {
  task.set("verified_commit", null);
}

module.exports = { head, branch, checkWorktree, verifyCommit, clearVerified };
