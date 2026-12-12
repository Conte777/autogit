---
name: commit
description: Commit changes with autogit when the user asks to create a commit.
---

Call the autogit MCP tool `commit` with the absolute repository path in `repoPath`.
Use staged changes by default. Set `stageMode` to `all` or `tracked` only when
the user requests that scope. Pass any reason the user gave in `hint`.
Follow the tool's branch approval rules and report each resulting commit.
