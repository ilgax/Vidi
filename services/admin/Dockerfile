FROM python:3.12-slim
LABEL io.vidi.configuration-preflight="v1"

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY . .
RUN sed -i 's/\r$//' /app/entrypoint.sh \
    && chmod 0555 /app/entrypoint.sh

USER 65534

CMD ["sh", "/app/entrypoint.sh"]
