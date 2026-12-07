# syntax=docker/dockerfile:1

# 1.
FROM node:24-alpine AS page
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# 2.
FROM golang:1.27-alpine AS program
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=page /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /wallet ./cmd/wallet  && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /consumer ./cmd/consumer

# 3.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=program /wallet /wallet
# The example event consumer; Compose runs it from this same image.
COPY --from=program /consumer /consumer
USER nonroot:nonroot
ENV ADDRESS=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/wallet"]
