# Building from Source

Requires Go 1.26+.

```bash
go build -o gtnh-daily-updater .
```

Or install into your Go bin:

```bash
go install .
```

## Windows

Embedding the included manifest file prevents unnecessary UAC admin prompts:

```powershell
# Install rsrc (one-time setup)
go install github.com/akavel/rsrc@v0.10.2

# Generate the Windows manifest resource
rsrc -manifest gtnh-daily-updater.manifest -arch amd64 -o rsrc_windows_amd64.syso

# Build the executable (go will automatically link the .syso file)
go build -o gtnh-daily-updater.exe .
```

For another Windows architecture (for example, 386), keep `GOARCH` and `rsrc -arch` aligned:

```powershell
$env:GOARCH = "386"
rsrc -manifest gtnh-daily-updater.manifest -arch $env:GOARCH -o "rsrc_windows_$($env:GOARCH).syso"
go build -o gtnh-daily-updater.exe .
```

## Tests

```bash
go test ./...
go vet ./...
```
