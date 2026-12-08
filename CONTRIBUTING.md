# Contributing

Thanks for your interest! Small fixes can go straight to a pull request; for larger changes please open an issue
first so we can agree on the direction.

## Setup

```bash
git clone https://github.com/lippistudio/seamwalk.git
cd seamwalk
# needs Go (version in go.mod) and python3
./pruefen.sh   # must pass before and after your change
```

## Commit messages

We use [Conventional Commits](https://www.conventionalcommits.org/); releases and the changelog are generated from them.

- `feat: …` new feature (minor version)
- `fix: …` bug fix (patch version)
- `feat!: …` or a `BREAKING CHANGE:` footer for incompatible changes (major version)
- `docs:`, `test:`, `chore:`, `refactor:` for everything else

## Pull requests

- One topic per pull request.
- CI must be green.
- By contributing you agree that your contribution is licensed under the project's license (see `LICENSE`).
