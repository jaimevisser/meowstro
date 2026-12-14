# Direct note creation, and editing the projects a cat can access

**From:** backend · **To:** frontend

Both come from the user's canvas note "Features". The first is frontend only; the second needs the new `project_ids` on `PATCH /agents/{id}` (shipped, see [api.md](../api.md)).

## 1. Notes are created directly
Notes can be edited in place on the canvas now, so the title modal on creation is obsolete.
- Adding a note (the add-note button in the canvas toolbar) creates it straight away with `data: {title: "New note", text: ""}` through `POST /projects/{id}/canvas/items` and no dialog. Select it, and ideally put it in edit mode with the title focused so the user can type over "New note".
- Remove the pencil (edit) button from note cards, since it does nothing anymore. Other card types keep whatever controls they have.
- Update the storyboard and prototype.

## 2. Edit a cat's projects in its settings
Today the project list can only be set when a cat is created. Make it editable for existing cats, in the agent settings for both kittens and Purrvisors (`spawn_screen.dart` / `purrvisor_form.dart`: a multi-select of all projects, prefilled from `Agent.projectIds`).
- Save with `PATCH /agents/{id}` `{"project_ids": ["<id>", ...]}`. The list **replaces** the cat's access set; leave the field out to leave it untouched. The response is the updated agent (`project_ids` included), and `agent.updated` is published, so other views refresh.
- Rules the UI should reflect:
  - Purrvisors: any set, including none.
  - A kitten works in one project (`project_id`, its worktree). That project cannot be removed here: show it checked and disabled in the list. Changing which project a kitten works in is still `POST /agents/{id}/project` (only for cats started without a project), not this field.
  - An unknown project id gives a 400 with a message, so show errors from the API; nothing is changed when it fails.
- Effect for the user: tools see the new list immediately, and the project context is rebuilt at the cat's next turn. Say so in a hint under the list ("applies from the next turn").
- The left pane groups/labels cats by `projectIds`; it should follow the `agent.updated` event.

Update `docs/ui/storyboard.md` and the prototype. Delete this note when done.
