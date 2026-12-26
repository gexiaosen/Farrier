# Appcast fixtures

Real Sparkle appcasts captured on 2026-12-26 from the apps installed on the
reference machine, kept as snapshots so parser tests are stable.

| File | App | Feed URL | What it covers |
|---|---|---|---|
| `iina.xml` | IINA | https://www.iina.io/appcast.xml | `<sparkle:version>` elements, EdDSA signature, `<sparkle:deltas>` nested enclosures |
| `daisydisk.xml` | DaisyDisk | https://daisydiskapp.com/downloads/appcastFeed.php | `sparkle:version` / `sparkle:shortVersionString` attributes on the enclosure, DSA-only (no EdDSA) |
| `downie4.xml` | Downie 4 | https://software.charliemonroe.net/trial/downie/v4/updates.xml | Version attributes on the enclosure plus EdDSA, two items |
| `playcover.xml` | PlayCover | https://raw.githubusercontent.com/PlayCover/PlayCover/update/appcast.xml | Standard elements; a prerelease listed without `<sparkle:channel>` |
| `compositor.xml` | Compositor | https://raw.githubusercontent.com/robbietilton/Compositor/main/appcast.xml | Release notes in `<changes>` |
| `buholaunchpad.xml` | BuhoLaunchpad | https://pub-assets1.drbuho.com/buholaunchpad/releases/appcast.xml | Localized `<sparkle:releaseNotesLink xml:lang>` |
| `s2arm.xml` | S2Arm | https://dl.s2arm.com/appcast/mac.xml | Minimal one-item feed with EdDSA |