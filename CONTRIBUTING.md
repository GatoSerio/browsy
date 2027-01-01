# Helping with Browsy

Problems and ideas go in the [issues](https://github.com/GatoSerio/browsy/issues). Security problems go by e-mail: see [SECURITY.md](SECURITY.md).

## Send a change

1. Before a larger change, open an issue to talk about it. A small fix can come straight as a pull request.
2. How to run Browsy from its source code is in the [README](README.md#development).
3. Run `make test`, and `npm run lint` in `web`.
4. Sign off each commit, as below, and open the pull request. Say what it changes and how you tested it.

To correct or add a language, see [docs/languages.md](docs/languages.md).

## The licence of what you send

Browsy is under the [GNU AGPL](LICENSE.md), version 3 or later. What you send comes in under that same licence, and the copyright stays yours. There is no other agreement to sign.

We ask you to sign off each commit. With that you state the [Developer Certificate of Origin 1.1](https://developercertificate.org/): in short, that you wrote the change or may pass it on under this licence, and that your name and e-mail address stay public with it. Git adds the line for you:

```bash
git commit -s
```

It looks like this, with your own name and address:

```
Signed-off-by: Ana Silva <ana@example.com>
```

Forgot it? `git commit --amend -s --no-edit` adds it to your last commit.
