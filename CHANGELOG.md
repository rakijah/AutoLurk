# Changelog

All notable changes to this project are documented here. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- Channels opened outside AutoLurk while it has nothing to watch are no longer shown as watched forever

## [2.0.0] - 2026-12-21

### Breaking

- AutoLurk is rewritten in Go. Data from 1.x has to be migrated once, see the 2.0.0 release notes. The `compose.yaml` file changed, download it again

### Added

- Images for 32-bit ARM (ARMv6 and ARMv7)

### Changed

- `AUTOLURK_HOSTS` takes host names separated by commas
- A channel watched outside AutoLurk is shown as watched for 6 minutes after its last channel points instead of 11
- Updated dependencies

### Fixed

- The Settings page no longer reloads the settings over and over
- A watch streak kept before a restart is no longer counted again after it
- A reward that has to be chosen on Twitch first, like the Pokémon evolutions, is set aside after 10 minutes without progress instead of being watched for nothing
- A reward watched on several days, like the Pokémon evolutions, shows which day it's on and when the next day opens, instead of showing as earned after the first day
- A reward from a reward campaign is added to the claimed drops once Twitch reports it claimed
- A channel watched outside AutoLurk is no longer shown as watched forever when AutoLurk has nothing else to watch

## [1.1.0] - 2026-12-21

### Added

- Search Twitch categories when adding them to the whitelist or blacklist
- An `.env.example` file for the environment variables

### Changed

- Drop settings are grouped into one Drops panel
- The Status page is tidier: other channels are listed in Watch slot 1 while a drop is mined, and Claimed drops spans both columns
- The account selection is now a dropdown with avatars

### Removed

- The "Needs your action" panel on the Status page; these drops are shown on the Campaigns page

## [1.0.0] - 2026-12-20

### Added

- Initial release
