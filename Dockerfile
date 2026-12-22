FROM golang:1.26 AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=N/A
ARG DATE=N/A
ARG COMMIT=N/A
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-X github.com/mgfan1/gophkeeper/internal/buildinfo.Version=${VERSION} \
      -X github.com/mgfan1/gophkeeper/internal/buildinfo.Date=${DATE} \
      -X github.com/mgfan1/gophkeeper/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/server ./cmd/server

FROM gcr.io/distroless/static:nonroot

COPY --from=build /out/server /server
USER nonroot:nonroot
EXPOSE 3200
ENTRYPOINT ["/server"]
