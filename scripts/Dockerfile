FROM postgres:16-bookworm

RUN apt-get update && apt-get install -y \
    curl \
    unzip \
    && curl https://rclone.org/install.sh | bash \
    && apt-get clean && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY backup.sh .
RUN chmod +x backup.sh

USER 1000

CMD ["./backup.sh"]
