# confer

`confer` is a tiny web-based config center for editing and serving application
config over plain HTTP.

It is intentionally small: a Web editor, a raw HTTP config endpoint, and local
file storage.

## Run

```bash
go run . -addr :8088 -data ./data
```

Open:

```text
http://127.0.0.1:8088
```

## API

```text
GET  /configs/{app}
PUT  /configs/{app}
POST /configs/{app}
GET  /api/apps
GET  /api/configs/{app}
```

App names may contain letters, numbers, `.`, `_`, and `-`. When the app name has
no extension, `.yaml` is appended for storage.

## Use With gox

```go
cfg, err := httpadapter.New(
	"http://127.0.0.1:8088/configs/order-service.yaml",
	httpadapter.WithWatch(5*time.Second),
)
```

## Scope

First version:

- Web editing
- Raw HTTP delivery
- File storage
- Atomic save

Not included:

- Authentication
- Database storage
- Gray release
- Version history
- Nacos or Apollo protocol compatibility
