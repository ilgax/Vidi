FROM python:3.12-slim

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY . .

USER 65534

CMD ["sh", "-c", "for i in $(seq 1 10); do alembic upgrade head && break || (echo 'Migration failed, retrying in 3s...' && sleep 3); done; alembic current >/dev/null 2>&1 && uvicorn app.main:app --host 0.0.0.0 --port 8000 || (echo 'All migration attempts failed — refusing to start' && exit 1)"]