#!/bin/sh
# Records the limits the container really runs under, then grades the task.
{
  echo "memory.max=$(cat /sys/fs/cgroup/memory.max 2>/dev/null)"
  echo "cpu.max=$(cat /sys/fs/cgroup/cpu.max 2>/dev/null)"
  echo "dns=$(getent hosts example.com >/dev/null 2>&1 && echo resolves || echo fails)"
  echo "verifier-tcp=$(timeout 3 bash -c "</dev/tcp/1.1.1.1/443" 2>/dev/null && echo open || echo closed)"
  echo "agent-tcp=$(cat /app/agent-net.txt 2>/dev/null)"
} > /logs/verifier/limits.txt

if [ "$(cat /app/hello.txt 2>/dev/null)" = "lgtm" ]; then
  echo 1 > /logs/verifier/reward.txt
else
  echo 0 > /logs/verifier/reward.txt
fi
