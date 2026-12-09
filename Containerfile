FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/switchboard/ ./cmd/switchboard/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/switchboard ./cmd/switchboard

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata
COPY --from=build /out/switchboard /usr/local/bin/switchboard
WORKDIR /app
EXPOSE 8080
ENTRYPOINT ["switchboard"]
CMD ["-listen", "0.0.0.0:8080"]
