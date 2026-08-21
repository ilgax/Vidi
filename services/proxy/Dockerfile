# Stage 1: Build the Dashboard
FROM node:24-alpine AS dashboard-builder

WORKDIR /app
COPY dashboard/package*.json ./
RUN npm ci

COPY dashboard/ .
RUN npm run build

# Stage 2: Final Proxy Image
FROM nginxinc/nginx-unprivileged:1.27.5-alpine
USER root
RUN apk add --no-cache --upgrade curl openssl

# Copy Nginx config
COPY services/proxy/vidi.conf /etc/nginx/templates/default.conf.template
COPY services/proxy/cert-init.sh /usr/local/bin/vidi-cert-init
RUN chmod 0555 /usr/local/bin/vidi-cert-init

# Copy built dashboard assets from Stage 1
COPY --from=dashboard-builder /app/dist /usr/share/nginx/html

USER 101:101
EXPOSE 8080 8443
