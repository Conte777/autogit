# Approval for commits to protected branches

Supersedes [ADR 0005](0005-protected-branch-consent-over-mcp.md).

## Decision

The agent checks consent. The MCP server enforces the repository's branch
rules and the user's global policy. The server cannot see the conversation
or verify who approved a commit.

An explicit request to commit these changes to a named branch in this
repository grants approval. Ask only when that approval is missing. A
general request to commit leaves the target branch unspecified.

The CLI accepts a direct command on the current branch. The Claude Code
hook requires `force` on a protected branch. Neither grants MCP permission.

## Why the agent checks consent

Claude Code Remote Control could advertise support for MCP elicitation
while showing the approval dialog only on the computer running the session.
The agent can ask in the conversation the user already has open.

A tool argument such as `confirmed` would let the agent supply its own
proof of consent. A second call would prove only that the agent tried twice.
We accept that an agent can miss the instruction when the user enables
`mcp.allowProtectedBranch`. The setting defaults to false and a cloned
repository cannot enable it.

## Why the stop instruction belongs in the error

The server registers tools before it knows the repository. Only the commit
request identifies the branch and the policy that applies. If the policy
blocks the commit, the server refuses before staging files or contacting
the model. Its response tells the agent to stop and report the restriction.
Only the user can choose to run the manual commands in that response.

A technical error can occur after Git has recorded part of a split. The
agent checks the history and index before retrying the remaining changes.
