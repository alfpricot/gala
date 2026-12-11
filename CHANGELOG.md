# Changelog

## 1.1.0 (2026-12-11)

### Features

* **release:** tag nested Go modules in an app release (#31) (#30)
* add minorOnZero to keep breaking changes on 0.x (#28)

### Bug Fixes

* **git:** keep the release header in annotated tag messages (#33) (#32)

## 1.0.0 (2026-11-14)

### Breaking Changes

* **release:** finalize prereleases, read TOML literals, and bound publish inputs (#25)
* **release:** stream hook output, add hookTimeout, and keep tokens out of hooks (#24)
* **release:** refuse an existing next tag and ambiguous tag prefixes (#22)

### Features

* **release:** add release --resume and fix the help and install pin (#26)

### Bug Fixes

* **release:** undo a failed push or tag and print the manual recovery steps (#23)

## 0.3.1 (2026-10-29)

### Bug Fixes

* **release:** refuse a release whose changelog is gitignored (#20)

## 0.3.0 (2026-10-29)

### Features

* **release:** add version files, hooks, and per-package managers (#17)

### Bug Fixes

* **release:** resolve hooks like exec and always report released (#18)

## 0.2.0 (2026-10-28)

### Features

* **manager:** add a nuget manager for .NET packages (#12)
* read .gala.toml as an alternative config file name (#9)

### Bug Fixes

* keep every monorepo anchor inside the batched log range (#10)

## 0.1.1 (2026-10-27)

### Bug Fixes

* require the reference right after a closure keyword (#5)
* read refs from the subject and closure footers only (#4)
* stop repeating refs and tidy the no-release reason (#3)

## 0.1.0 (2026-10-27)

### Features

* gala release engine

### Bug Fixes

* give the release workflow a git identity (#1) (#1)
