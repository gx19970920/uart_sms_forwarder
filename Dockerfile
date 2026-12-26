# 用于 GitHub Action 的 Dockerfile
# 这个 Dockerfile 假设编译产物已经在外部构建完成

FROM alpine:3.21

# 安装运行时依赖
RUN apk add --no-cache ca-certificates tzdata wget

# 设置时区为上海
ENV TZ=Asia/Shanghai

WORKDIR /app

ARG TARGETARCH=amd64

# 从外部编译的产物复制文件
COPY ./bin/uart_sms_forwarder-linux-${TARGETARCH} ./uart_sms_forwarder

# 创建必要的目录（兼容现有 Unraid /mnt/user/appdata/sms 与串口设备属主，后续确认权限后再切非 root）
RUN mkdir -p /app/data /app/logs && \
    chmod 755 /app/uart_sms_forwarder

# 设置数据卷
VOLUME ["/app/data"]

# 暴露端口
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/health >/dev/null || exit 1

# 启动服务
ENTRYPOINT ["./uart_sms_forwarder"]
