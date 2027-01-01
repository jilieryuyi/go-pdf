# Development Plan Addendum — 2027-01-01

## 1043 validation correction

The first uncached run of `TestObjectResolverReadObjectChecksCancellationBeforePublication` failed because the test targeted `baselineCtx.checks + 1`. The successful baseline count already includes the final `readObject` publication check, so the extra increment placed cancellation after the function had returned.

The regression now targets `baselineCtx.checks`, canceling on the final measured check. Runtime validation of this corrected test remains pending.

Run the focused test first:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadObjectChecksCancellationBeforePublication$' -count=1
```

Then run the syntax package and full suite.
## 1044 — Indirect stream-length publication cancellation

`resolveStreamLengthContext` now checks cancellation after indirect scalar identity, exact-integer, and byte-budget validation, immediately before returning the usable stream length. A deterministic regression measures the successful context-check count and cancels on the newly added final check; it asserts that no nonzero length is returned.

Runtime validation is pending. Run:

```sh
go test ./internal/syntax -run '^TestObjectResolverStreamLengthChecksCancellationBeforePublication$' -count=1
```

Then run the syntax package and the full suite.

The canonical `docs/DEVELOPMENT_PLAN.md` is a 2.75 MB file. Attempts to update its blob through the GitHub file interface failed at the transport layer; this addendum records the new work item without replacing or truncating the existing plan.
