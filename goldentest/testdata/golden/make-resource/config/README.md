# Config

Application configuration is the process environment, loaded by
`config.Load()` in `cmd/server`. Edit `../.env` — `gombit new` already
wrote it with a generated JWT secret. Do not copy `../.env.example`
over it: that file uses the public development placeholder, which
production rejects. Recreate `../.env` only if it is missing, and set
`GOMBIT_JWT_SECRET` to a real random value if you do. Do not put
secrets in `VITE_*` variables.
