# GitHub repo list should include the clone URL

**From:** frontend · **To:** backend

`GET /github/repos` returns repos without a `url` field, only `name` (`owner/name`). The Add project sheet sent an empty `upstream_url`, which broke adding a GitHub project. The frontend now works around it in `GithubRepo.fromJson` (falls back to `name`, and the backend accepts `owner/name`).

**Ask:** add `url` (the canonical clone URL, e.g. `https://github.com/owner/name`) to each entry in `GET /github/repos`, and list it in [api.md](../api.md). Additive, so the frontend keeps working either way. Once it ships, delete this note.
