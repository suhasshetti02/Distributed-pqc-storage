# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /app

# Install build dependencies
RUN apk add --no-cache git

# Copy dependency manifests
COPY go.mod go.sum ./

# Download dependencies (with retries)
RUN go mod download || go mod download || go mod download

# Copy the rest of the source code
COPY *.go ./
COPY p2p/ ./p2p/

# Build the Go app
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o distributed-pqc-storage .

# Final stage
FROM alpine:latest

WORKDIR /root/

# Install runtime utilities (curl for healthchecks, ca-certificates)
RUN apk add --no-cache curl ca-certificates

# Create standard persistent data directories
RUN mkdir -p /data/shards /data/metadata && chmod 755 /data

# Copy the binary from the builder stage
COPY --from=builder /app/distributed-pqc-storage .

# Run the binary
ENTRYPOINT ["./distributed-pqc-storage"]
