# Build a bootable Debian base and a local APT mirror. No project context.
FROM debian:bookworm-slim
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
 systemd-sysv udev dbus kmod linux-image-cloud-arm64 initramfs-tools zstd \
 e2fsprogs dpkg-dev iproute2 iputils-ping openssh-server python3 python3-systemd \
 ca-certificates procps less psmisc && update-initramfs -u
RUN mkdir -p /mirror/partial && apt-get -o Dir::Cache::archives=/mirror --download-only -y install \
 nginx certbot curl tar sqlite3 openssl cron sudo bubblewrap util-linux git ufw fail2ban logrotate acl \
 mariadb-server mariadb-client postgresql postgresql-client redis-server proftpd-basic proftpd-mod-crypto \
 varnish php8.2-fpm php8.2-cli php-cli php-fpm php-mysql php-pgsql php-sqlite3 php-curl php-xml php-mbstring php-zip php-gd php-intl php-bcmath php-soap php-imagick php-redis php8.2-opcache restic rsync \
 && cd /mirror && dpkg-scanpackages . /dev/null > Packages
RUN apt-get -o Dir::Cache::archives=/mirror --download-only -y install nodejs sshpass \
 && cd /mirror && dpkg-scanpackages . /dev/null > Packages
# These are already installed in the builder. APT download is needed for
# DeployCP's side-by-side runtime installer, even on a Python-equipped host.
RUN cd /mirror && apt-get download python3.11-minimal libpython3.11-minimal libpython3.11-stdlib \
 python3.11-venv python3-pip-whl python3-setuptools-whl python3-distutils python3-lib2to3 \
 && dpkg-scanpackages . /dev/null > Packages
