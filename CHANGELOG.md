# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## Unreleased

### Fixed

- On Wayland, a wake-up from another goroutine arriving just as a short event
  loop timeout expired could end the loop with a "context canceled" error. The
  wake-up and the timeout together are no longer an error; cancelling the
  caller's own context, or losing the compositor, is still reported.
