#!/bin/sh
echo lgtm > /app/hello.txt
# Network probe from the agent phase.
timeout 3 bash -c '</dev/tcp/1.1.1.1/443' 2>/dev/null && echo open > /app/agent-net.txt || echo closed > /app/agent-net.txt
