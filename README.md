# kobo-android-bridge

Shows an Android reading app on a Kobo e-reader. The app runs on your server; the Kobo gets only the picture of its screen. Made for Palmknihy library loans, which open only in the Palmknihy app.

<p align="center"><img src="docs/demo.gif" width="420" alt="Demo"></p>

![How it works](docs/how-it-works.svg)

Android 13 runs in a Docker container (redroid). Next to it runs inkcast, the server of this project: it reads Android's screen, sends only the changed parts to a KOReader plugin on the Kobo, and passes your taps back to Android.

## Server

Linux x86_64 with Docker:

```sh
git clone https://github.com/chladas0/kobo-android-bridge
cd kobo-android-bridge
sudo ./host-setup.sh      # loads the kernel drivers Android needs
cp .env.example .env      # fill it in
docker compose up -d --build
```

Open `http://<server>:8080`, sign in with `ADMIN_TOKEN`, and do this once on the live screen:

1. Register the device ID that the page shows at [google.com/android/uncertified](https://www.google.com/android/uncertified).
2. Open Play Store, sign in and install the app.
3. Open the app and sign in.

For use outside your LAN, put it behind HTTPS, for example with Caddy:

```
bridge.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

## Kobo

```sh
kobo/build.sh https://bridge.example.com "$KOBO_TOKEN" Library
```

Copy everything in `dist/kobo` onto the Kobo over USB, hidden folders included, and eject. After the restart the main menu has a `Library` item. Touch works as on a phone, the page buttons turn pages, and Back on the app's main screen returns to the Kobo. The plugin updates itself from the server.

## Screen size

| Kobo | WIDTH | HEIGHT | DPI |
|---|---|---|---|
| Clara HD, Clara 2E, Clara BW, Clara Colour | 1072 | 1448 | 300 |
| Libra H2O, Libra 2, Libra Colour | 1264 | 1680 | 340 |
| Forma, Sage | 1440 | 1920 | 400 |
| Elipsa, Elipsa 2E | 1404 | 1872 | 380 |
| Nia | 758 | 1024 | 212 |

## Backups

`backup.sh` saves Android's data, with the Google and app sign-ins, to `/var/backups/kobo-android-bridge`. `restore.sh <archive>` puts it back.

## Legal

This shows the app's screen. It does not copy books or remove DRM. Follow the terms of the app and of Google Play. [MIT license](LICENSE).
