# PersonaAR 边缘网关（ar.chaoset.com）。
# 官方 nginx 镜像 + 启动前刷新 Cloudflare IP 段（real_ip 用）。
ARG NGINX_VERSION=1.30.4

FROM nginx:${NGINX_VERSION}-alpine

ARG APK_MIRROR=mirrors.aliyun.com
RUN sed -i "s#dl-cdn.alpinelinux.org#${APK_MIRROR}#g" /etc/apk/repositories \
    && apk add --no-cache curl tzdata

# 官方镜像的 /docker-entrypoint.d/ 按文件名顺序执行：20* 在 envsubst 30* 之前，
# 保证模板渲染出的配置 include 的 CF 段文件已经就位。
COPY 20-fetch-cloudflare-ips.sh /docker-entrypoint.d/20-fetch-cloudflare-ips.sh
COPY fetch-cloudflare-ips.sh /usr/local/bin/fetch-cloudflare-ips.sh
RUN chmod +x /docker-entrypoint.d/20-fetch-cloudflare-ips.sh /usr/local/bin/fetch-cloudflare-ips.sh

# ${AR_DOMAIN} 由官方入口 envsubst 注入；nginx 运行时变量（$remote_addr 等）不受影响。
COPY default.conf.template /etc/nginx/templates/default.conf.template
