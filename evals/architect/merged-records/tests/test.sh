#!/bin/sh
# Забирает решение для разбора по rubric.md; оценку ставит разбор, здесь — только «решение записано».
cp /app/decision.md /logs/verifier/decision.md 2>/dev/null
git -C /app status --short > /logs/verifier/worktree.txt 2>&1
if [ -s /app/decision.md ]; then echo 1; else echo 0; fi > /logs/verifier/reward.txt
