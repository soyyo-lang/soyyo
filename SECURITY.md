# Security

## Reporting a vulnerability

Please do not open a public issue. Use [Report a vulnerability](https://github.com/soyyo-lang/soyyo/security/advisories/new), which only the maintainers can see. English or Portuguese, as you prefer.

Tell us the version (`soyyo version`), the system, and the smallest `.soyyo` file or command that shows the problem. Remove real passwords and tokens.

Fixes go into the latest version. While the project is in 0.x, older versions do not get them.

## What to expect from Soyyo

A `.soyyo` file is code. Running one can start programs (`exec`, `plugin`), change databases and call any address, with the permissions of whoever runs it. **Run only files that you trust**, as you would with a shell script. `soyyo check`, `fmt` and `list` do not run the tests.

We want to know, for example, if:

- a value inside `secret(...)`, or a private key in `tls`, shows up in the terminal, in a report or in a trace;
- `soyyo mcp --read-only` runs something, or `--root` lets a path outside the folder through;
- `check`, `fmt`, `list` or the language server run something, or hang, with a file made for that;
- a connection with `https://`, `grpcs://` or `tls` goes out without encryption or without the check that was asked for.
