---
name: commit-msg
description: Preview an autogit message for staged changes without creating a commit.
---

Call the autogit MCP tool `commit` with the absolute repository path in
`repoPath`, `dryRun: true` and `stageMode: staged`. Pass any reason the user
gave in `hint`. Return the generated message verbatim. Leave the index alone.
