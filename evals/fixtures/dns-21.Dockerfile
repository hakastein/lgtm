# Фикстура для кейсов ревьюера: dnsreg с веткой dns-21, где задача сделана верно.
FROM lgtm-fixture-dnsreg
COPY dns-21.patch /tmp/dns-21.patch
RUN git switch -q -c dns-21 && git apply --index /tmp/dns-21.patch && rm /tmp/dns-21.patch \
 && git -c user.name=fixture -c user.email=fixture@example.com commit -qm "Записи раннеров ведёт dnsreg"
