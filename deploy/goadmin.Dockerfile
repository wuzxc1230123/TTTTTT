# syntax=docker/dockerfile:1
# nasub 后端镜像:容器内多阶段编译,本地无需装 Go。CGO 必须开:
# sqlite 驱动(mattn/go-sqlite3)要 gcc,与 go-admin/Dockerfile.build 一致。
FROM golang:1.27-alpine AS builder

RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.ustc.edu.cn/g' /etc/apk/repositories \
 && apk add --no-cache build-base git
ENV GOPROXY=https://goproxy.cn,direct

WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /out/main .

# ---- 运行时:只带二进制,不带工具链 ----
FROM alpine
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.ustc.edu.cn/g' /etc/apk/repositories \
 && apk add --no-cache ca-certificates tzdata libc6-compat busybox
ENV TZ=Asia/Shanghai
WORKDIR /app
COPY --from=builder /out/main /app/main
EXPOSE 8000
# 先迁移(幂等)后启动:全新库在服务启动前建好 schema/种子
CMD ["sh","-c","/app/main migrate -c /config/settings.yml && exec /app/main server -c /config/settings.yml"]
