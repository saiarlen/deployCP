# Built from stdin with an empty context. Only package preparation needs a network.
FROM golang:1.26-bookworm AS compiler
FROM debian:bookworm-slim AS host
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends curl ca-certificates openssl sqlite3 logrotate nginx procps rsync iproute2 acl util-linux openssh-server python3
RUN DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends bubblewrap cron sudo && install -d -m0755 /run/sshd
RUN DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends restic
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends proftpd-basic proftpd-mod-crypto

FROM host AS php
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends php-fpm php-cli php-mysql php-pgsql php-sqlite3 php-curl php-gd php-mbstring php-xml php-zip php-intl php-bcmath

FROM php AS databases
RUN DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends mariadb-server mariadb-client postgresql postgresql-client gcc libc6-dev
COPY --from=compiler /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:/usr/sbin:/usr/bin:/sbin:/bin

FROM databases AS recovery
RUN DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends redis-server
