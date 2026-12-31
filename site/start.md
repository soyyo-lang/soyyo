# Get started

## Install

With Go:

```
go install github.com/soyyo-lang/soyyo@latest
```

Without Go, download the file for your system from [Releases](https://github.com/soyyo-lang/soyyo/releases) and put it in your PATH with the name `soyyo`.

::: tip On macOS
A file downloaded with a browser has to be released first:

```
chmod +x soyyo-darwin-arm64
xattr -d com.apple.quarantine soyyo-darwin-arm64
```
:::

## Your first test

```
soyyo init
soyyo run example.soyyo
```

`init` creates this file. It calls a public site, so you need the internet:

<<< ../internal/i18n/locales/en/starter.soyyo

## Three commands for every day

| Command | What it does |
|---|---|
| `soyyo check` | finds mistakes in the files, without running anything |
| `soyyo run` | runs the scenarios of the current folder |
| `soyyo fmt` | formats the files |

`soyyo help` shows the others, and `soyyo docs` prints the guide in your terminal.

## Where to go now

- **New here?** Follow the [seven lessons](/learn/first-test). They go from the first request to tests running in your CI.
- **Does your API have an OpenAPI or Swagger contract?** Start [from it](/openapi): the answers are checked without writing any shape.
- **Have a task to solve?** See the [recipes](/recipes).
- **Coming from another tool?** See the [comparison](/compare), read [the language](/guide/language) and look at the [examples](/examples).
