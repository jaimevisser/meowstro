# Commit attribution email (optional UI)

Cats' commits now carry `Co-Authored-By: <Cat> (Meowstro) <email>`. The node exposes the email: `GET /attribution` and `PUT /attribution {email}` (`""` resets) → `{email, default}` (see docs/api.md). Nothing is required of the frontend; a Settings field (node section) would let the user set a GitHub App noreply address (`<id>+<slug>[bot]@users.noreply.github.com`) to get an avatar. Delete this note once handled or declined.
