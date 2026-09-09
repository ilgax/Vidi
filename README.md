# Vidi

Self-hosted student device monitoring for tutoring and coaching. Manage Android
devices, iPhones and iPads from one teacher dashboard.

[Documentation](docs/README.md) · [Deployment](docs/production-deployment.md)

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

- [Public checkout setup](docs/public-release.md)
- [Android testing](docs/android-emulator.md) and [iOS management](docs/ios-client.md)
- [Deployment](docs/production-deployment.md) and [backup recovery](docs/backup-recovery.md)
- [All guides](docs/README.md) and [technical contracts](SPEC.md)

## License

Licensed under [AGPL-3.0-or-later](LICENSE).
