# Stage 1: Build the OnboardNG binary
FROM golang:1.27.3-alpine AS onboardngbuilder

# Install build tools for CGO and sqlite tools
RUN apk update && \
    apk add --no-cache \
    build-base \
    musl-dev \
    linux-headers \
    git \
    gcc \
    sqlite-tools && \
    rm -rf /var/cache/apk/*

WORKDIR /app

# Copy go.mod and go.sum files to download dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the source code
COPY . .

# Build the binary with CGO enabled
# -ldflags="-w -s" strips debug information and symbols, reducing the binary size
RUN go build -ldflags="-w -s" -o /onboardng .

# Final stage
FROM alpine/curl:latest

WORKDIR /

# Install TrueType fonts required for PDF/A-3B generation
RUN apk add --no-cache font-liberation && \
    mkdir -p /usr/share/fonts/truetype && \
    ln -s /usr/share/fonts/liberation /usr/share/fonts/truetype/liberation

COPY --from=onboardngbuilder /onboardng /onboardng
COPY src /src
COPY docs /docs

# Download and extract the browser directory
ARG ONBOARDFRONT_VERSION=v1.0.4
RUN mkdir -p /dist && \
    curl -fsSL "https://github.com/DOME-Marketplace/onboardfront/releases/download/${ONBOARDFRONT_VERSION}/dist.tar.gz" | \
    tar -xz -C /dist

HEALTHCHECK \
    --interval=60s \
    --timeout=5s \
    --start-period=10s \
    --start-interval=3s \
    --retries=3 \
    CMD curl -f http://localhost:7777/health || exit 1

# Expose the port the server runs on
EXPOSE 7777

# Run the binary
ENTRYPOINT ["/onboardng"]