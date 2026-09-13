FROM python:3.12-slim-trixie
LABEL io.vidi.configuration-preflight="v1"

# The Python base can lag Debian's fixes for the bundled Perl runtime.
RUN apt-get update \
    && apt-get install -y --no-install-recommends --only-upgrade perl-base \
    && dpkg --compare-versions "$(dpkg-query -W -f='${Version}' perl-base)" ge '5.40.1-6+deb13u1' \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY . .
RUN sed -i 's/\r$//' /app/entrypoint.sh \
    && chmod 0555 /app/entrypoint.sh

USER 65534

CMD ["sh", "/app/entrypoint.sh"]
