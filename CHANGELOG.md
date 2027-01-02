# Changelog

All notable changes to this project are documented here. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- A stream tag blacklist for idle channel badges. Streams with any of its tags are skipped, and a badge found while idle is canceled if its stream has one

### Changed

- Drop and campaign progress both show the time left, with the watched minutes in a tooltip. The campaign progress is hidden if the campaign has only one drop

## [2.5.0] - 2027-01-01

### Added

- "Mine channel points while idle" fills points slots that no channel on your list uses with live channels you follow, then with channels Twitch recommends to you
- Idle channel badges can also be searched in Twitch collections, such as VTubers or Horror Games, if none was found in the categories. Add your own collections or use the ones Twitch recommends to you
- Stream tags for idle channel badges are suggested while typing

### Changed

- The settings for idle channel badges are now in the "Idle mining" section

### Fixed

- Watch streaks and channel points could stay at 0 although a channel was watched. Watched minutes are now reported the way the Twitch website does it

## [2.4.0] - 2026-12-28

### Added

- Anonymous mode in the browser extension: streams you watch yourself can stop earning drops, points and watch streaks, or both. The extension icon has a red dot while such a stream plays. AutoLurk uses the slots such a stream leaves free, and mines no drop while you watch a stream only for its drops
- "Skip idle timer" in the Drops panel looks for a channel badge right away, without waiting for the 6 minutes of idling

### Changed

- AutoLurk mines a drop and watches two channels for watch streaks or channel points at the same time. A watch streak no longer interrupts a drop
- Idle channel badges are mined whenever there is no drop to mine, also while channels are watched for streaks or points
- Idle channel badges are searched in the 100 categories Twitch recommends most instead of 10, if recommended categories are turned on
- The log shows when no idle channel badge was found or the search for one failed
- Channels watched for streaks and points need far fewer requests. They no longer make progress on drops, such as those of categories that aren't on the whitelist
- A channel watched for a drop or an idle channel badge no longer earns channel points, unless it is one of your points channels
- Two channels watched outside AutoLurk now take both points slots, because Twitch counts points on only two channels at once
- The status page, the accounts page and the popup of the browser extension show the drop and the two points slots separately. An older extension shows only the first two channels until it is updated

## [2.3.0] - 2026-12-26

### Added

- An optional password, set in the Global Settings, that is needed to open AutoLurk. The browser extension needs it too and must be updated first

### Changed

- The settings page is now called Account Settings
- The intervals moved to the new Global Settings page and apply to all accounts. The values of the first account are kept
- Explanations in the Account Settings and of externally watched channels are now shown by question mark icons
- Both watch slots on the status page have the same height

## [2.2.0] - 2026-12-25

### Added

- "Mine channel badges while idle" looks for live channels with a watch badge while there is nothing else to watch, filtered by category, language and stream tags
- "Skip badge" in watch slot 1 skips a channel badge mined while idle for good and looks for another one
- A browser extension for Chromium browsers and Firefox tells AutoLurk within seconds which channels you watch yourself, shows the watch slots and can pause and resume mining

### Fixed

- A stream server that doesn't answer no longer stops AutoLurk from watching other channels
- A watch streak is still earned when the stream was only interrupted for a short time
- A failed lookup on Twitch no longer counts as the channel going offline, which stopped watching it and lost its watch streak
- Progress on one drop no longer changes the minutes of claimed drops and of drops that can't be earned yet
- "Only use channels that list the drop" no longer interrupts campaigns that only one channel can earn
- "Only use channels that list the drop" no longer interrupts a drop when Twitch fails to answer after a stream was updated
- Just Chatting drops are mined when there is also a sitewide reward
- Live updates from Twitch wait before reconnecting when the connection is closed right away
- Channel badges and sitewide rewards stay available and pinned when Twitch fails to answer during a campaign update
- Pausing no longer counts another minute on the drop that was watched
- A pinned reward watched on several days stays pinned while it waits for the next day
- Error messages on the status and campaigns pages disappear once loading works again
- Saving a setting on a page opened earlier no longer undoes changes to the channel points list

## [2.1.0] - 2026-12-24

### Added

- "Automatically earn badges for followed channels" adds followed channels to the channel badges while they have a watch badge
- "Import from follows" adds followed channels to the channel points
- The accounts page shows the watch slots of each account and can pause and resume its mining

### Changed

- Channels whose watch badge has ended are removed from the channel badges
- The end of a watch badge is also shown while the channel is offline
- A channel removed from the channel badges is not added again for the same badge
- The channel badges show when a channel only has a badge that needs a subscription

### Fixed

- Channel badges work with more than 50 channels in the list

## [2.0.1] - 2026-12-21

### Fixed

- Channels opened outside AutoLurk while it has nothing to watch are no longer shown as watched forever
- Turning on a channel's badge option while mining is stopped no longer crashes AutoLurk
- Campaigns keep updating when an update is due while AutoLurk is busy with something else
- Live updates from Twitch reconnect when mining is resumed right after pausing it
- Drops no longer show negative minutes
- No false "No connection to Twitch" alert when campaigns are updated less often than every 2 hours
- AutoLurk no longer starts when a file with accounts, settings or history can't be read, instead of overwriting it
- An account no longer freezes when the clock jumps forward
- Channels of a campaign that went offline are no longer picked as live
- An expired login no longer logs out a newer one after mining restarted
- Refreshing while the login check fails no longer makes AutoLurk retry without a delay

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
