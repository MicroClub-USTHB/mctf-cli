# Starter Dockerfile. Delete if your challenge is static.
FROM python:3.12-alpine

WORKDIR /app
RUN adduser -D ctf && \
    pip install --no-cache-dir flask

COPY src/ /app/

USER ctf
EXPOSE 8000

HEALTHCHECK --interval=5s --timeout=5s --retries=3 \
    CMD wget -q -O - http://127.0.0.1:8000/ >/dev/null || exit 1

CMD ["python", "app.py"]
