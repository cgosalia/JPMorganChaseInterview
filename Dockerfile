FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/order-management .

FROM alpine:3.22
RUN addgroup -S app && adduser -S -G app app
COPY --from=build /out/order-management /usr/local/bin/order-management
USER app
ENV HTTP_ADDR=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/order-management"]
