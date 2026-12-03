# Config

Application configuration is the process environment, loaded by
`config.Load()` in `cmd/server`. Edit `../.env` (already written by
`gombit new` with a generated JWT secret). Do not copy `../.env.example`
over it — that file uses the public development placeholder, which
production rejects. Do not put secrets in `VITE_*` variables.
