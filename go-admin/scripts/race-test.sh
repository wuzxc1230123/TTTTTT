#!/bin/sh
# race-test.sh — 竞争检测门禁：本机无 gcc 时在 golang 容器内跑 -race。
# 覆盖 nasub 并发热区（dial 令牌/登录互斥、channels 队列、logstore 同步、
# newapi 客户端、secret 盒）。CI 或发版前执行，输出 FAIL 即未过门禁。
set -e
PKGS="./app/nasub/service/dial/ ./app/nasub/service/channels/ ./app/nasub/service/logstore/ ./app/nasub/service/newapi/ ./app/nasub/service/secret/"

if command -v gcc >/dev/null 2>&1; then
    CGO_ENABLED=1 go test -race -count=1 $PKGS
    exit $?
fi

echo "no local gcc — running the race detector in golang:1.27-alpine" >&2
case "$(uname -s)" in
MINGW*|MSYS*)
    # Git Bash：pwd -W 给原生盘符路径（E:/…），docker 直接接受；
    # -w 的 /src 用 MSYS_NO_PATHCONV 防 Git Bash 把它改写成 C:/Program Files/Git/src。
    ROOT="$(pwd -W 2>/dev/null || pwd)"
    export MSYS_NO_PATHCONV=1
    ;;
*) ROOT="$(pwd)" ;;
esac
exec docker run --rm -v "$ROOT:/src" -w /src golang:1.27-alpine sh -c \
    "apk add --no-cache build-base git >/dev/null 2>&1 && CGO_ENABLED=1 go test -race -count=1 $PKGS"
