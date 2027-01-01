FROM lgtm-fixture-dns-21
COPY defects.patch /tmp/defects.patch
# Верный вариант уходит и из истории: ревьюер не должен найти его в reflog.
RUN git apply --index /tmp/defects.patch && rm /tmp/defects.patch \
 && git -c user.name=fixture -c user.email=fixture@example.com commit -q --amend --no-edit \
 && git reflog expire --expire=now --all && git gc -q --prune=now
