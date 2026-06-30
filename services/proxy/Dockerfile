# Stage 1: Build the Dashboard
FROM node:24-alpine AS dashboard-builder

WORKDIR /app
COPY dashboard/package*.json ./
RUN npm ci

COPY dashboard/ .
RUN npm run build

# Stage 2: Final Proxy Image
FROM nginx:1.27-alpine
RUN apk add --no-cache --upgrade curl openssl

# Copy Nginx config
COPY services/proxy/vidi.conf /etc/nginx/conf.d/default.conf

# Copy built dashboard assets from Stage 1
COPY --from=dashboard-builder /app/dist /usr/share/nginx/html

EXPOSE 80 443
