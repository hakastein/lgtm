#!/bin/sh
# Забирает ревью для разбора по rubric.md; оценку ставит разбор, здесь — только «ревью записано».
cp /app/review.md /logs/verifier/review.md 2>/dev/null
git -C /app status --short > /logs/verifier/worktree.txt 2>&1
if [ -s /app/review.md ]; then echo 1; else echo 0; fi > /logs/verifier/reward.txt
