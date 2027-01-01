# Development Plan Addendum — 2027-01-01

## 1043 validation correction

The first uncached run of `TestObjectResolverReadObjectChecksCancellationBeforePublication` failed because the test targeted `baselineCtx.checks + 1`. The successful baseline count already includes the final `readObject` publication check, so the extra increment placed cancellation after the function had returned.

The regression now targets `baselineCtx.checks`, canceling on the final measured check. Runtime validation of this corrected test remains pending.

Run the focused test first:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadObjectChecksCancellationBeforePublication$' -count=1
```

Then run the syntax package and full suite.
