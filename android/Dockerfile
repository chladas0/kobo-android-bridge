# Android 13 (redroid) with Google Play services from MindTheGapps.
FROM alpine:3.20 AS gapps
ARG GAPPS_URL=https://github.com/s1204IT/MindTheGappsBuilder/releases/download/20240226/MindTheGapps-13.0.0-x86_64-20240226.zip
ARG GAPPS_MD5=eee87a540b6e778f3a114fff29e133aa
RUN apk add --no-cache busybox-static \
 && wget -qO /gapps.zip "$GAPPS_URL" \
 && echo "$GAPPS_MD5  /gapps.zip" | md5sum -c - \
 && mkdir /out && unzip -q /gapps.zip 'system/*' -d /out

FROM redroid/redroid:13.0.0-latest
COPY --from=gapps /out/system /system
COPY --from=gapps /bin/busybox.static /kab/busybox
COPY start.sh /kab/start.sh
ENTRYPOINT ["/kab/busybox", "sh", "/kab/start.sh"]
