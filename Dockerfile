# The Kiko server as a container (docker compose builds it; so can Cloud Run and most hosts).
# Build it yourself:  docker build -t kiko-server .

# 1. Build: a full Go toolchain compiles one self-contained program (shared/ and web/ are inside it).
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kiko-server .

# 2. Run: a tiny image with only the program and certificates (no shell, no package manager).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /kiko-server /kiko-server
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/kiko-server"]
