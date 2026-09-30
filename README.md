# Vidi

Student device monitoring for tutoring and coaching. Teachers manage Android
devices, iPhones and iPads from one dashboard. Vidi runs as a single hosted
service; it is not packaged for self-hosting.

[Documentation](docs/README.md)

## Features

- DNS monitoring, browsing activity and domain/category filtering
- Android app limits, screen-time requests and VPN recovery
- Apple MDM enrollment, inventory and installed-app compliance checks
- Remote lock requests, live device health and alerts
- English and Turkish, light and dark themes

Supports Android 13+ and iOS/iPadOS 16+. Protection is best-effort on personal
devices. iOS app checks report installation only.

Built with Vue, Go, FastAPI, Kotlin, NanoMDM and PostgreSQL/TimescaleDB.

## Development

Preview the dashboard with sample data:

```sh
cd dashboard
npm ci
npm run preview:ui
```

Open `http://127.0.0.1:5178`. The preview runs without a backend and resets on restart.

For the full stack, follow the [emulator setup guide](docs/android-emulator.md)
for Docker, JDK and Firebase prerequisites, then run from the repository root:

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
```

Open `http://localhost:5173` and sign in as `dev` with `DEV_PASSWORD` from the
local `day2.env`. Stop the stack with `.\scripts\dev.ps1 down`.

## Documentation

See the [documentation index](docs/README.md) for feature guides, contracts and
operating procedures.

## License

Licensed under [AGPL-3.0-or-later](LICENSE).
