FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/index.html web/tsconfig.json ./
COPY web/src/ src/
RUN npm run build

FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/

FROM backend AS backend-test
COPY migrations/ migrations/
CMD ["go", "test", "-count=1", "./..."]

FROM backend AS build
RUN CGO_ENABLED=0 go build -trimpath -o /server ./cmd/server

FROM backend AS browser-fixtures
RUN CGO_ENABLED=0 go test -c -o /tavern.test ./internal/tavern

FROM mcr.microsoft.com/playwright:v1.55.1-noble AS browser-test
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY --from=browser-fixtures /tavern.test /tavern.test
COPY migrations/ /migrations/
COPY web/playwright.config.ts ./
COPY web/tests/ tests/
ENV CI=1
CMD ["npm", "test"]

FROM scratch AS app
WORKDIR /app
COPY --from=build /server /app/server
COPY --from=web /src/web/dist /app/web/dist
USER 65532:65532
EXPOSE 8080
CMD ["/app/server"]
