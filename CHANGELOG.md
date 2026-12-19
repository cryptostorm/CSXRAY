# CSXRAY Changelog

All notable changes to this project will be documented in this file.

## [1.0.3] - 2026-12-19

- Updated bundled Xray-core to v26.11.9.
- Updated VLESS configuration generation to use the new Xray outbound settings format, replacing the nested vnext/users structure.
- Rebuilt native Xray libraries with updated Go linker flags for compatibility with recent Xray-core and Go versions.
- Stripped debugging information from the bundled Xray libraries, reducing the APK size by approximately 35%.
- Removed the debug signing configuration from the Gradle release build.
- Restored the original cryptostorm APK signing certificate used in v1.0. Subsequent releases will continue using this certificate.
- Incremented versionCode to 4 and versionName to 1.0.3.
- Expanded language support from 7 to 26 languages, matching the Windows client.
- Added corresponding country flag assets to the language selector.

New languages: Italian, German, French, Dutch, Finnish, Spanish, Polish, Hindi, Norwegian (Bokmål), Czech, Turkish, Danish, Serbian (Latin), Greek, Ukrainian, Portuguese (Brazil), Hebrew, Bulgarian, and Hungarian.

IMPORTANT: Due to v1.0.2 inadvertently being signed with a different certificate, users running that version must uninstall it before installing v1.0.3. Users running v1.0 with the original signing certificate can upgrade normally.

## [1.0.2] - 2026-04-14

- Updated the bundled Xray-core to the latest
- Updated the Xray config to a new user ID and the xtls-rprx-vision flow

## [1.0.1] - 2025-11-22

- Switched to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
- Fixed the IPv6 routability-detecting code so that it can detect changes that occur after the app starts.

## [1.0] - 2025-11-21

### Initial release
