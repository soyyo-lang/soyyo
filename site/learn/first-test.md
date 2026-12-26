# 1. Your first test

In seven short lessons you will test a small online shop, from a single request to a whole project running in your CI. Each lesson builds on the one before.

## Open the shop

The shop is a demo API. It keeps everything in memory, so you can't break it. In a terminal, start it and leave it running:

```
go run github.com/soyyo-lang/soyyo/examples/api@latest
```

It needs [Go](https://go.dev/dl/) and listens on `http://127.0.0.1:8099`. It prints nothing: that is fine.

## Write the test

In another terminal, create an empty folder and, in it, the file `health.soyyo`:

```soyyo [health.soyyo]
scenario "the shop is open" {
  http "asks the shop" {
    get: "http://127.0.0.1:8099/health"
    expect { status: 200, body: { ok: true } }
  }
}
```

Read it aloud: *in the scenario "the shop is open", make an HTTP request; I expect status 200 and a body where `ok` is true.*

- A **scenario** is a test. It has a name in plain words.
- `http` is an **action**: a step that does something. The text after it is only a description.
- `expect` says what the result has to look like.

## Run it

```
soyyo run health.soyyo
```

```
✓ health › the shop is open 5.0ms

PASSED  1 passed  1 steps, 2 checks in 5.6ms
```

## Break it on purpose

A test you have never seen fail is a test you can't trust. Change `true` to `false` and run it again:

<!-- fails: expected  false -->
```soyyo [health-broken.soyyo]
scenario "the shop is open" {
  http "asks the shop" {
    get: "http://127.0.0.1:8099/health"
    expect { status: 200, body: { ok: false } }
  }
}
```

```
✗ health › the shop is open 1.4ms
    http asks the shop  health.soyyo:2
      body.ok  line 4
        expected  false
        got       true
      → GET http://127.0.0.1:8099/health
      ← 200 OK
        content-type: application/json

        {"ok":true}
```

It shows the field, the line, what you expected, what came, and the whole conversation with the server. You rarely need to run it again just to understand.

## Find mistakes without running

Now type `gett` instead of `get`, and use `check`:

```
soyyo check health.soyyo
```

```
health.soyyo:3:5: error: `gett` does not exist in http  [field.unknown]
     3 |     gett: "http://127.0.0.1:8099/health"
       |     ^^^^
  hint: did you mean `get`?
```

`check` never touches the network. In [VS Code and Zed](/editors), the same errors appear while you type.

## Try it

Stop the shop with Ctrl+C and run the test. What does the message tell you to do?

::: details Answer
It says that nothing is listening at `127.0.0.1:8099`, and suggests adding `eventually: 30s` if the service is still starting. That is lesson 4. Start the shop again before you go on.
:::

Next: [describe the result](/learn/describe).
