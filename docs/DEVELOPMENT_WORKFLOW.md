# Development Workflow Rules

## Mandatory test commands after every code commit

Every development handoff that creates a new code commit MUST include the next test command(s) directly in the ChatGPT conversation response.

This is a required delivery rule, not an optional suggestion.

1. **Always show executable commands in the conversation.** Do not merely link to this document, say "run the tests", or require the user to search the repository for the commands.
2. **Give the next concrete test step after each code commit.** Include copy-and-paste-ready Bash commands, with the relevant package or test scope and useful flags such as `-count=1` and an appropriate `-timeout`.
3. **Order tests from focused to broad.** Start with the narrow regression test(s) for the change, then the affected package, and then `go test ./...` when appropriate. Include `go test -race`, `go vet ./...`, or other checks when they are the next required validation step.
4. **Match commands to the actual change.** Do not provide generic or unrelated commands. If the change affects a specific package or regression, name that target explicitly.
5. **Be honest about execution status.** Distinguish commands that the developer has actually run from commands that the user should run next. Never report an unexecuted command as passed.
6. **Do not omit the commands when tests are blocked.** Explain the blocker and still provide the exact command(s) the user can run in the project environment.
7. **Repeat this handoff on every subsequent code commit.** A previous response's test commands do not satisfy the requirement for a later commit.

### Required commit handoff format

After each code commit, include a section in the conversation response similar to:

```bash
go test ./path/to/affected/package -run '^TestRelevantRegression$' -count=1 -timeout=60s
go test ./path/to/affected/package -count=1 -timeout=180s
go test ./... -count=1 -timeout=300s
```

Replace the example package and test names with the real targets for that commit. Include only applicable commands, but always provide at least the next concrete test command. The commands must appear as literal command text in the response so the user can copy and execute them immediately.
