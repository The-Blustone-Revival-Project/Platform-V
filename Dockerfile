# SPDX-License-Identifier: GPL-3.0-only
FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMAND=platformv
RUN CGO_ENABLED=0 go build -trimpath -o /service ./cmd/${COMMAND}
RUN mkdir /empty && chmod 700 /empty
FROM scratch
COPY --from=build /service /service
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /empty /data
COPY --from=build --chown=65532:65532 /empty /device-analytics/collection
COPY --from=build --chown=65532:65532 /empty /device-analytics/keys
COPY --from=build --chown=65532:65532 /empty /device-analytics/reports
COPY LICENSE /LICENSE
COPY internal/avatar/NOTICE.md /licenses/default-avatar-NOTICE
COPY config/nicknames/google-profanity-words/LICENSE /licenses/google-profanity-words-MIT
COPY internal/nicknames/NOTICE.md /licenses/nickname-data-NOTICE
USER 65532:65532
ENTRYPOINT ["/service"]
