FROM alpine:3.21

ARG PB_VERSION=0.40.6
ARG TARGETARCH
ARG PB_ARCH

RUN apk add --no-cache unzip ca-certificates tzdata \
    && ARCH="${PB_ARCH:-${TARGETARCH:-amd64}}" \
    && if [ "$ARCH" = "arm" ]; then ARCH="armv7"; fi \
    && wget -O /tmp/pb.zip "https://github.com/pocketbase/pocketbase/releases/download/v${PB_VERSION}/pocketbase_${PB_VERSION}_linux_${ARCH}.zip" \
    && unzip /tmp/pb.zip -d /pb/ \
    && rm /tmp/pb.zip

WORKDIR /pb

EXPOSE 8090

CMD ["/pb/pocketbase", "serve", "--http=0.0.0.0:8090"]
