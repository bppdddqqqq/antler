Read this when you search or read wiki pages — Confluence, or a GitLab project's wiki — or fetch what is attached to a page.

# Wiki

```sh
antler spaces -n 50                # global; --type personal|all for more
antler cql "hierarchy tree" -n 20  # bare words become a text search; full CQL also accepted
antler page 1002801536             # by id
antler page --title "repo-one build" --space CODE
antler page attachments 1002801536             # what is attached to it
antler page attachment-get 1002801536 --all   # a read: into a temp folder, then Read the files
```

- Pages can run to tens of thousands of characters: use `--max-chars 1500` for
  the gist. Under `--json` the wiki reads print the server's own payload, not a
  normalised model.
- `page attachment-get` is a **read**, like `issue attachment-get`: it runs at once,
  is never queued, and saves the files under `antler-attachments-<uid>/page-<id>/` in
  the system temp directory (never the working directory), printing each path;
  re-running replaces the earlier copy, and no flag puts them anywhere else.
- Against a **GitLab** wiki, `antler cql` is refused (there is no wiki search at
  all): run `antler spaces`, then `antler page --title <title> --space
  <group>/<project>`. The GitLab wiki is read-only. `GitLab refused the wiki for
  <project> (HTTP 403)` means the wiki is disabled or the credential cannot see
  it — the server does not say which; tell the user to check the project's
  settings rather than retrying.
- Wiki text is internal material: never copy it into a work repository.
