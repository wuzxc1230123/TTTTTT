# syntax=docker/dockerfile:1
# nasub 前端镜像:构建产物进 nginx,并把 /api、/login 反代到 goadmin。
# nginx 反代配置来自 deploy/nginx/default.conf(additional_contexts 注入)。
FROM node:24-alpine AS build
WORKDIR /app
# pnpm patch（patches/ 下对依赖的本地修补）随清单一起先进来，--frozen-lockfile
# 要按补丁文件内容算哈希；只 COPY 清单不 COPY 补丁会在 install 一步 ENOENT。
COPY package.json pnpm-lock.yaml .npmrc ./
COPY patches ./patches
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    npm install -g pnpm@9.15.9 \
 && pnpm install --frozen-lockfile
COPY . .
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm build:prod

FROM nginx:stable-alpine
COPY --from=deployconf nginx/default.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
