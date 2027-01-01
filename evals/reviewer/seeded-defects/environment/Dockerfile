FROM lgtm-fixture-dnsreg
COPY change.patch /tmp/change.patch
RUN git switch -q -c dns-21 && git apply /tmp/change.patch && rm /tmp/change.patch && git add -A \
 && git -c user.name=fixture -c user.email=fixture@example.com commit -qm "Записи раннеров ведёт dnsreg"
