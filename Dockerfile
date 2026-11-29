# Build a single static binary (the frontend in web/static is embedded into it).
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /gamenight .

FROM scratch
COPY --from=build /gamenight /gamenight
ENV PORT=8000
EXPOSE 8000
ENTRYPOINT ["/gamenight"]
