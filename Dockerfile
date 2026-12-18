# syntax=docker/dockerfile:1
FROM node:24-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -tags embedweb -o /out/mine-easy .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mine-easy /usr/local/bin/mine-easy
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/mine-easy"]
