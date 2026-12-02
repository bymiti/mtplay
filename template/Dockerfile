# Builds the tic-tac-toe server with its client embedded. Run from the repo
# root, since the server imports the framework's packages:
#   docker build -f template/Dockerfile -t mtplay-tictactoe .
FROM node:24-alpine AS client

WORKDIR /app/template/client
COPY template/client/package.json template/client/package-lock.json ./
RUN npm ci
COPY template/client/ ./
RUN npm run build

FROM golang:1-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=client /app/template/client/static/dist template/client/static/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /server ./template/cmd/tictactoe

FROM gcr.io/distroless/static:nonroot
COPY --from=builder /server /server
ENV ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/server"]
