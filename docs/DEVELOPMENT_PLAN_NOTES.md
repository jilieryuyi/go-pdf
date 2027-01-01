# Development Plan Addendum — 2027-01-01

## 1043 — Check cancellation before publishing source-resolved indirect objects

`ObjectResolver.readObject` parses a complete indirect object with a context-aware parser, detaches token and stream metadata from the temporary ReaderAt window, adjusts source offsets, and performs source-range validation before returning. A final context check now protects this publication boundary. The deterministic regression verifies that cancellation returns a zero object and releases the read-window lease exactly once.

The initial regression targeted `baselineCtx.checks + 1`, which was after the function's last check. It was corrected to target `baselineCtx.checks`. The user's root `debug.log`, committed at `a92c80d5fc38fbac4b881f6ca98ee4509c0b7aea`, records the focused 1043/1044 tests, the full syntax package, all seven packages via `go test ./... -count=1 -timeout=120s`, and `go vet ./...` all exiting successfully.

## 1044 — Check cancellation before publishing indirect stream lengths

`resolveStreamLengthContext` checks cancellation after indirect scalar identity, exact-integer, and byte-budget validation, immediately before returning the usable stream length. Its deterministic regression measures the successful context-check count and cancels on that final check, asserting that no nonzero length is returned.

The initial regression also targeted `baselineCtx.checks + 1`; it was corrected to target `baselineCtx.checks`. The same uncached root `debug.log` records both focused publication-cancellation tests and the syntax/full-suite/vet commands passing with exit code 0.

## Validation record

The user-provided root `debug.log` at `a92c80d5fc38fbac4b881f6ca98ee4509c0b7aea` records:

```sh
go test ./internal/syntax -run '^(TestObjectResolverStreamLengthChecksCancellationBeforePublication|TestObjectResolverReadObjectChecksCancellationBeforePublication)$' -count=1 -timeout=60s
go test ./internal/syntax -count=1 -timeout=60s
go test ./... -count=1 -timeout=120s
go vet ./...
```

All four commands exited 0. The full suite reported success for all seven packages. This is validation from the user's supplied log; it was not rerun in this session.

The canonical `docs/DEVELOPMENT_PLAN.md` is a 2.75 MB file. Its existing task entries are retained; this addendum records the latest validation without replacing or truncating the canonical plan.

## 1045 — Check cancellation before publishing resolved compressed indirect objects

`readCompressedObject` resolves the object-stream container, acquires a shared decoded payload, builds or reuses its header index, and parses the selected member. The member parser already performs its own final cancellation check, but the resolver then wraps that value into an `IndirectObject` and returns it without a resolver-level publication check. Add a final `ctx.Err()` check after successful member parsing and before constructing the returned indirect object.

The deterministic regression measures the successful resolver path's context-check count, cancels on the exact final check, and verifies that no partial indirect object is returned. It also verifies that the decoded-payload lease, byte budget, waiter queue, and shared-call entry are all released after cancellation.

Focused validation command:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadCompressedObjectChecksCancellationBeforePublication$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
go vet ./...
```

The latest user-provided `debug.log` (log commit `15d385b89c98d7782fdbb2eadbca708300a30327`) records `go test ./... -timeout=300s` and `go vet ./...` passing, but the test output includes cached packages and does not include the new #1045 regression. Runtime validation of #1045 is pending.

## Development-plan status note

The canonical `docs/DEVELOPMENT_PLAN.md` still labels #1043 runtime validation as pending. This is stale: the user's uncached log at `a92c80d5fc38fbac4b881f6ca98ee4509c0b7aea` records the corrected #1043 and #1044 focused tests, the uncached syntax package, the uncached seven-package suite, and vet all exiting successfully. The canonical plan has not been rewritten because its 2.75 MB blob update previously failed through the GitHub file interface; the addendum is the current validation record.

## 1046 — Check cancellation before returning cached resolver objects

A cache hit in `resolveContextAttempt` previously performed its admission checks under `r.mu`, moved the entry in the LRU, and returned the cached `IndirectObject` without a final cancellation check. Add a final `ctx.Err()` check after loading the cached value and before changing LRU state or returning it. This keeps canceled callers from receiving a cached result at the cache-publication boundary.

The deterministic regression first populates the cache, measures the successful cache-hit context-check count, then cancels on the exact final check. It asserts `context.Canceled`, a zero returned object, and preservation of the valid cached entry.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverCacheHitChecksCancellationBeforePublication$' -count=1 -timeout=60s
```

Runtime validation is pending the next user-provided root `debug*.log` results. The prior latest log did not run this test and showed cached results for several packages.

## 1047 — Check cancellation before delivering an in-flight resolver result

A waiter on `resolveCall.done` already checked its context immediately after waking, but then inspected the producer-cancellation flag before returning the shared object/error. Cancellation could arrive during that interval and the waiter would still receive the completed result. Add a final waiter-context check immediately before returning the shared result.

The deterministic regression installs a completed in-flight call, measures the normal waiter path's context checks, and cancels on the exact delivery check. It verifies that the waiter receives `context.Canceled` and no object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverInflightWaiterChecksCancellationBeforePublication$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided `debug*.log` results.


## 1048 — Check cancellation before delivering a shared decoded object stream

A waiter that finds an in-flight decoded object-stream call increments its lease count and waits for completion. The successful completion path checked cancellation after waking, but then returned the shared payload and lease without a final delivery check. Cancellation in that interval could still hand decoded bytes to the waiter. The successful waiter path now creates its lease, checks the waiter's context immediately before delivery, and releases that lease if cancellation wins.

The deterministic regression installs a completed shared call, measures the successful path's context checks, and cancels on the exact final delivery check. It verifies that no payload or call is returned and that the final lease removes the call, clears the payload, and closes the release signal.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodedObjectStreamWaiterChecksCancellationBeforePublication$' -count=1 -timeout=60s
```

Runtime validation is pending the next user-provided root `debug*.log` results.


### #1048 test follow-up — completed-call lease fixture

The first user-run validation exposed a regression-test fixture error, not a production-path failure: the manually installed completed call started with `refs=1`, incorrectly retaining a producer lease that had already completed. The waiter then released its own lease and correctly left one reference, contradicting the test's expected final cleanup. The fixture now starts at zero references so the acquiring waiter owns the only lease. Re-run the focused test and syntax package before treating #1048 as validated.


## 1049 — Prefer cancellation over object-stream header validation errors at publication

The header builder previously checked ctx.Err() only when metadata validation or parsing had succeeded. If the caller was canceled while a validation error was being produced, the builder could return and cache that non-context error even though cancellation had arrived before result publication. The builder now checks cancellation unconditionally after the work and again under headerMu, so neither a parsed header nor a cached validation error is published to a canceled caller.

The regression uses a deterministic context that becomes canceled at the publication-lock checkpoint while the stream metadata is invalid. It verifies context.Canceled, no cached header/error, no active builder, and no retained header-budget reservation.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectStreamHeaderBuilderCancellationOverridesValidationFailure$' -count=1 -timeout=60s
```

Runtime validation is pending the next user-provided root debug*.log results.


## 1049 follow-up — Align existing cancellation checkpoint assertions

The first user-side run confirmed the new regression passes, but four pre-existing header cancellation tests still asserted the old `ctx.Err()` call counts. The unconditional post-work cancellation check now also runs when metadata/header parsing fails, and the publication-lock check runs once more before publishing; these are intentional checks required to prevent stale validation errors from being cached after cancellation. Updated the four exact-count assertions to include the two final publication checks. No production behavior changed in this follow-up.

Focused validation remains pending the next root debug*.log report.

## 1050 — Prefer cancellation over compressed object-stream metadata errors

`readCompressedObject` resolves the object-stream container and performs allocation-free `/ObjStm` metadata validation before acquiring decoded bytes. If the caller canceled while that container/metadata work was in progress, the function could return a malformed-metadata error without observing cancellation. It now checks `ctx.Err()` immediately after metadata inspection, regardless of whether validation succeeded, so cancellation takes precedence before decode work begins.

The regression seeds a cached stream container with invalid `/Type`, measures the normal cache-resolution context checks, then cancels exactly at the new post-validation checkpoint. It asserts `context.Canceled` and a zero returned indirect object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverCompressedMetadataValidationPrefersCancellation$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
```

Full-suite validation is warranted after the focused and syntax-package tests pass because this change affects the resolver's compressed-object path.

## 1050 test follow-up — Target the post-validation checkpoint

The first user-side run showed four context checks on the baseline compressed-object path. The fourth check is already the unconditional `ctx.Err()` immediately after `validateObjectStreamMetadata`; the test had incorrectly scheduled cancellation for check five, which never occurs on the invalid-metadata early-return path. The regression now cancels on the measured baseline count (check four), targeting the intended checkpoint without changing production code. Re-run the focused test, syntax package, and full suite before recording runtime validation as complete.

## 1051 — Prefer cancellation over an invalid compressed-container type error

After resolving a type-2 xref entry's object-stream container, `readCompressedObject` previously returned the structural “not a stream” error immediately when the resolved value was not a `Stream`. Cancellation arriving during the cache/in-flight resolution could therefore lose to that validation error. The resolver now checks the caller context immediately after retrieving the container value and before returning the type error.

The regression seeds the resolver cache with a non-stream indirect object, measures the baseline resolution checks, and cancels at the new post-resolution checkpoint. It asserts `context.Canceled` and a zero indirect object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverCompressedContainerTypePrefersCancellation$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.

## 1052 — Prefer cancellation over early compressed-object xref diagnostics

The compressed-object resolver has several structural checks before resolving the object-stream container: self-reference, missing/non-in-use container entries, and nonzero container generation. These branches previously returned their validation errors without observing cancellation that arrived after the caller entered compressed-object resolution. Each branch now checks `ctx.Err()` immediately before returning its structural diagnostic.

A table-driven regression covers all four cases (self-reference, missing container, free/non-in-use container, and nonzero container generation). Each case measures the baseline checkpoint and cancels exactly at that validation boundary, asserting `context.Canceled` and a zero returned object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverCompressedXRefValidationPrefersCancellation$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.

## 1053 — Decoded object-stream producer cancellation overrides decode errors

The decoded-object-stream producer previously preserved an already-recorded structural/decode error when `ctx.Err()` became non-nil at the producer's pre-publication checkpoint. That allowed an unsupported filter or another decode failure to win over caller cancellation. The producer now unconditionally replaces the result with the observed context error and marks the shared call as producer-canceled, allowing live waiters to retry instead of inheriting a stale decode failure.

Added `TestDecodedObjectStreamProducerCancellationOverridesDecodeError`. It establishes the context-check baseline for an unsupported filter, cancels exactly at the first producer publication checkpoint after the decode error is produced, and asserts cancellation, no returned payload/call, and no retained call or budget reservation.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodedObjectStreamProducerCancellationOverridesDecodeError$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.

## 1054 — Shared decoded-stream error waiter checks cancellation at delivery

A waiter that observed a completed shared decoded-object-stream call with a non-cancellation error checked its context after waking, released its lease, and returned the shared error without a final delivery check. Cancellation racing with lease release could therefore lose to the shared decode error. The waiter now checks `ctx.Err()` after releasing the lease and immediately before returning that error.

Added `TestDecodedObjectStreamErrorWaiterChecksCancellationBeforePublication`, which measures the admission/wakeup/error-delivery checkpoints and cancels exactly at the final checkpoint. It asserts that cancellation is returned and the shared call's final lease is released.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestDecodedObjectStreamProducerCancellationOverridesDecodeError|TestDecodedObjectStreamErrorWaiterChecksCancellationBeforePublication)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.

## 1055 — Decoded-stream cancellation rechecked under publication lock

A follow-up review found that the decoded-stream producer's second, mutex-protected cancellation checkpoint only replaced a nil result. If cancellation arrived after the pre-lock check while the producer was waiting to acquire `r.mu`, an earlier structural decode error could still be published. The lock-protected checkpoint now unconditionally replaces the result with the observed context error and marks the producer canceled, matching the pre-lock behavior.

Extended `TestDecodedObjectStreamProducerCancellationOverridesDecodeError` to exercise both the pre-lock checkpoint and the publication-lock checkpoint. Both cases assert cancellation, no returned payload/call, and fully released decoded-stream budget/call state.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodedObjectStreamProducerCancellationOverridesDecodeError$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1055 validation follow-up — Correct cancellation checkpoint assertions

The first user-provided run after #1055 reported two test failures while `go vet ./...` passed. The decoded-stream producer's baseline now includes six context-error checks: the pre-lock cancellation checkpoint and the publication-lock checkpoint are both intentionally executed even when the earlier checkpoint cancels. The regression had correctly triggered cancellation at the pre-lock checkpoint (call five), but incorrectly asserted that no subsequent lock-protected check would execute. It now expects the final sixth check while retaining the exact cancellation trigger at call five; the separate lock-checkpoint case still cancels at call six.

The #1051 compressed-container regression had the same off-by-one assumption in the other direction. Its measured cache-resolution baseline is four checks, and the post-resolution cancellation checkpoint is already included in that count. The test now cancels at the measured baseline count rather than baseline plus one.

No production code changed in this follow-up. Re-run the focused producer/container regressions and the syntax package before considering these fixes validated.


## 1056 — Prefer cancellation over early stream-length xref diagnostics

`resolveStreamLengthContext` checked the caller context on entry, but its early xref validation branches returned structural errors directly when the referenced object was missing/not in use, had a generation mismatch, or had an out-of-range source offset. Cancellation arriving during those checks could therefore lose to a format diagnostic. Each early error branch now checks `ctx.Err()` immediately before returning the structural error.

Added `TestObjectResolverStreamLengthXRefValidationPrefersCancellation`, covering all three validation classes across four cases (missing entry, non-in-use entry, generation mismatch, and out-of-range offset). Each subtest confirms the normal path has one admission check, then cancels exactly at the new error-exit checkpoint and asserts `context.Canceled` with a zero stream length.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverStreamLengthXRefValidationPrefersCancellation|TestDecodedObjectStreamProducerCancellationOverridesDecodeError|TestObjectResolverCompressedContainerTypePrefersCancellation)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1056 validation follow-up — Correct xref error-path baseline count

The first user-side run after #1056 showed that the normal xref-error path performs two context checks: initial admission and the newly added final check immediately before returning the xref diagnostic. The regression incorrectly expected only the admission check. Its baseline assertion now expects both checks; the cancellation case remains scheduled for the second check. No production behavior changed in this test correction.

## 1057 — Prefer cancellation over stream-length parser diagnostics

`resolveStreamLengthContext` previously released its ReaderAt window after `ParseIndirectObjectPrefixContext` and then returned parser/read diagnostics without a resolver-level cancellation check. A cancellation racing with a malformed indirect stream-length object could therefore be masked by a syntax error. The resolver now checks `ctx.Err()` immediately after parsing and releasing the read-window lease, before publishing either a parsed value or parser diagnostic.

Added `TestObjectResolverStreamLengthParseErrorPrefersCancellation`, which measures the malformed-object parse path and cancels at the post-parse checkpoint. It asserts `context.Canceled` and a zero stream length; the baseline confirms the same input produces a parser diagnostic without cancellation.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverStreamLengthXRefValidationPrefersCancellation|TestObjectResolverStreamLengthParseErrorPrefersCancellation|TestObjectResolverStreamLengthChecksCancellationBeforePublication)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1056 validation follow-up — Trigger cancellation at the measured xref error checkpoint

The latest user log showed the four #1056 cases still returned their structural xref errors. The baseline count is two (entry admission plus the xref-error checkpoint), but the cancellation test had scheduled cancellation at count three, which is never reached on these early-return paths. The test now cancels at the measured second check. This is a test-only correction.

## 1058 — Prefer cancellation over stream-length value validation errors

After a stream-length indirect object parses successfully, `resolveStreamLengthContext` validates object identity, numeric type, exact integer representation, and the configured byte budget. Those validation-error branches previously returned structural diagnostics without rechecking cancellation, allowing cancellation that arrived during the validation work to lose. Each identity, scalar-integrality, and byte-budget error exit now checks `ctx.Err()` before returning its diagnostic.

Added `TestObjectResolverStreamLengthValueValidationPrefersCancellation` for identity mismatch, non-number values, and non-integer numbers. Each case first confirms its normal structural error, then cancels at the measured final validation checkpoint and expects `context.Canceled` with a zero length. Existing large-integer budget tests remain in place for the integer-boundary behavior.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverStreamLengthXRefValidationPrefersCancellation|TestObjectResolverStreamLengthParseErrorPrefersCancellation|TestObjectResolverStreamLengthValueValidationPrefersCancellation|TestObjectResolverStreamLengthChecksCancellationBeforePublication)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1059 — Prefer cancellation over stream-length read and retry diagnostics

Review of `resolveStreamLengthContext` found that its read-error exits could return diagnostics after the read-window lease was released without a final context check. This affected zero-byte reads (including `io.ErrUnexpectedEOF` and source errors), partial parses accompanied by non-EOF read errors, EOF-limited parser diagnostics, object-size-limit parser diagnostics, and the no-growth retry exit.

The resolver now checks `ctx.Err()` after releasing the lease on the zero-byte path and immediately before each read/parser/retry diagnostic return. Successful scalar parsing continues to ignore an error associated only with unused trailing bytes, preserving the established complete-object behavior.

Added `TestObjectResolverStreamLengthReadErrorsPreferCancellation` covering zero-byte reads with and without an error and a partial parse accompanied by a non-EOF read error. Each case confirms its uncanceled diagnostic first, then cancels exactly at the new final checkpoint and expects `context.Canceled` with a zero length.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverStreamLengthReadErrorsPreferCancellation|TestObjectResolverStreamLengthXRefValidationPrefersCancellation|TestObjectResolverStreamLengthParseErrorPrefersCancellation|TestObjectResolverStreamLengthValueValidationPrefersCancellation|TestObjectResolverStreamLengthChecksCancellationBeforePublication)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1059 test-trigger correction — Use the measured final checkpoint

The first user run of #1059 showed all three new subtests still returning their baseline I/O diagnostics. Inspection confirmed the implementation already checks cancellation after `readAtWindowContext` and again after releasing the lease; the test's `baselineCtx.checks + 1` scheduled cancellation one call beyond the final early-return checkpoint. The baseline count includes the new final check itself, so the regression now cancels at `baselineCtx.checks`, matching the established checkpoint-driven tests elsewhere in this file. No production-code change was needed for this correction.


The #1059 regression table was also extended to exercise the EOF-short-read parser exit and the configured `MaxObjectBytes` parser-limit exit. These complement the zero-byte and non-EOF source-error cases, so every reachable early parser/read diagnostic branch has a cancellation-precedence check.


## 1060 — Prefer cancellation over object-read diagnostics

Review of `ObjectResolver.readObject` found that cancellation could arrive while parsing or while validating a parsed object's identity/source ranges, then lose to a parser, I/O, or structural diagnostic. The zero-byte read path also released its read-window lease and returned immediately without a final context check.

The resolver now checks cancellation after releasing the read-window lease, before returning zero-byte and parser/read diagnostics, and before returning parsed-object identity/range validation errors. The existing final successful-object publication check remains in place.

Added `TestObjectResolverReadErrorsPreferCancellation` for zero-byte reads with and without source errors, EOF- and object-size-limited parser diagnostics, partial parsing with a non-EOF read error, and object identity mismatch. Each case establishes its uncanceled baseline, then cancels at the measured final diagnostic checkpoint and asserts a zero object plus `context.Canceled`.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverReadErrorsPreferCancellation|TestObjectResolverStreamLengthReadErrorsPreferCancellation|TestObjectResolverStreamLengthParseErrorPrefersCancellation|TestObjectResolverStreamLengthValueValidationPrefersCancellation)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1061 — Read-window cancellation precedence

The latest user test log exposed a compile-time issue in the #1060 regression test: `IndirectObject` contains a non-comparable `Token`. The zero-value assertion now uses `reflect.DeepEqual`, which is already imported in the test file.

A follow-up review of `readAtWindowContext` found two cancellation-precedence gaps. First, an external `ReserveReadBytes` callback could cancel the context and return an ordinary error; the callback error was returned without checking cancellation. The resolver now checks the context immediately after the callback and releases any external lease returned alongside its error. Second, cancellation during `ReaderAt` could be hidden by an invalid byte-count diagnostic because the count was validated before checking the context. The context is now checked immediately after `ReadAt` and before interpreting the returned count.

Added regression coverage for both callback-error/cancellation precedence (including exactly-once external release) and cancellation during `ReaderAt` with an invalid count (including deferred lease release).

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverReadErrorsPreferCancellation|TestObjectResolverReadReservationErrorPrefersCancellation|TestObjectResolverReadCancellationPrecedesInvalidReaderAtCount|TestObjectResolverRejectsInvalidReaderAtByteCount)$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.

### Read-window cancellation after buffer allocation

`readAtWindowContext` rechecks the context after allocating its bounded read buffer and before calling `ReaderAt`. This prevents cancellation that occurs during a potentially large allocation from starting unnecessary external I/O. `TestObjectResolverReadAtWindowCancellationAfterAllocationSkipsReaderAt` verifies that the reader is not called and that the read-byte budget and concurrency slot are returned.


## 1063 — Canceled read-slot admission must not leak capacity

The read-slot semaphore and the caller's cancellation channel can become ready simultaneously. Go's `select` may choose either case; if it chooses the free slot, the subsequent read-budget admission must still observe cancellation and return that slot before any reservation or I/O begins.

Added `TestObjectResolverReadAtWindowCanceledContextDoesNotLeakAcquiredSlot`. It repeatedly invokes read-window admission with an already-canceled context while a slot is available, asserting cancellation, no ReaderAt call, and zero retained read bytes, budget waiters, or slots on every iteration. This exercises both select outcomes without depending on which outcome a particular iteration takes.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowCanceledContextDoesNotLeakAcquiredSlot$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1064 — Precheck cancellation before read-slot selection

The #1063 regression confirms canceled admission does not leak a slot, but the admission path could still enter a select with both a free slot and an already-closed cancellation channel. Go may select the slot branch transiently before the subsequent budget check rejects the canceled context.

`readAtWindowContext` now checks `ctx.Err()` after validating the requested window and before selecting a read slot. This avoids unnecessary slot acquisition for already-canceled calls. Cancellation racing after this precheck remains handled by the existing budget admission checks, which release any slot selected concurrently with cancellation.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowCanceledContextDoesNotLeakAcquiredSlot$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1065 — Verify cancellation is observed before read-slot selection

Added a focused regression for the #1064 admission precheck. The test uses an already-canceled context whose `Done()` method records observation. `readAtWindowContext` must return from its initial `Err()` check without evaluating the slot-selection `select`, so `Done()` is never called and no read slot, byte reservation, or waiter is retained. This specifically distinguishes the early precheck from relying on the later budget-acquisition cleanup.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowPrechecksCancellationBeforeSlotSelect$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1066 — Cancellation while waiting for a read slot

Added a deterministic regression for the `readAtWindowContext` slot-wait branch. The test holds the only read slot, waits until the request has entered the `select` through an observing context, then cancels it. The call must return `context.Canceled` without entering byte-budget admission, changing the held slot, or leaving queued waiters/reserved bytes behind. This complements #1065, which verifies cancellation before the slot select, and #1063, which covers simultaneous readiness of cancellation and an available slot.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowCancellationWhileWaitingForSlotDoesNotReserveBudget$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1067 — Return an acquired read slot when byte-budget admission is canceled

Added a deterministic regression for the boundary after read-window admission acquires a concurrency slot but before the byte reservation is admitted. A gated context pauses the budget admission's initial cancellation check; the test confirms the slot is already held, cancels the context, then resumes admission. The call must return `context.Canceled` and release the slot without retaining reserved bytes or queued budget waiters.

This complements #1066 (cancellation while waiting to acquire a slot) by covering cancellation immediately after successful slot acquisition. No production change was required: the existing budget-admission error path correctly returns the slot.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowCancellationAfterSlotBeforeBudgetAdmission$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.
 

## 1068 — Release transient read slot after nonblocking budget rejection

Added an integration-level regression for the nested/non-waiting read path. The test occupies the complete aggregate read-byte budget, then asks `readAtWindowContext` for a one-byte nonblocking window. Admission must fail without invoking ReaderAt, return the transiently acquired read slot, preserve the pre-existing four-byte reservation, and leave the waiter queue empty. Releasing the original reservation must return accounting to zero.

This covers the `tryAcquire` rejection path through the resolver's slot lifecycle, rather than testing the budget helper in isolation. No production change was required.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowNonblockingBudgetRejectionReleasesSlot$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1069 — Nonblocking nested read cancellation under the budget mutex

Added a deterministic regression that holds the aggregate read-budget mutex while a nonblocking read acquires its read slot and completes `tryAcquire`'s pre-lock context check. After releasing the mutex, the test pauses at the under-lock context check, cancels the context, and resumes admission. The operation must return `context.Canceled` without reserving bytes, queueing a waiter, invoking ReaderAt, or leaking the acquired slot.

This specifically exercises the second cancellation check in `sourceReadBudget.tryAcquire` and the resolver cleanup path that returns a slot when admission fails.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowNonblockingCancellationAfterBudgetLock$' -count=1 -timeout=60s
```

Runtime validation is pending user-provided root `debug*.log` results.


## 1070 — Preserve queued byte-budget waiter priority for nested reads

The nonblocking nested-read admission path uses sourceReadBudget.tryAcquire, which intentionally refuses new reservations whenever an older waiter is queued. This preserves FIFO backpressure: a small nested read must not consume currently available bytes and indefinitely delay an older request that needs a larger contiguous reservation.

Added an integration regression that reserves four of eight bytes, queues an older five-byte request, then attempts a one-byte nonblocking nested read. The nested read must be rejected without calling ReaderAt or retaining its transient concurrency slot; the original reservation and queued waiter must remain unchanged. Releasing the original reservation must then grant the queued request, and final accounting must return to zero.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowNonblockingAdmissionPreservesQueuedWaiter$' -count=1 -timeout=60s
```

Runtime validation is pending the next user-provided root `debug*.log` results.


## 1071 — Disambiguate the nonblocking-admission test context helper

The supplied root `debug.log` showed that the syntax package could not compile: a later read-budget regression redeclared the existing `observedErrContext` test helper with a different field layout. The duplicate type and method declarations also caused follow-on undefined-field diagnostics.

Renamed only the later, call-counting helper to `countedErrContext` and updated its single test instantiation. The earlier `observedErrContext` helper and its existing tests remain unchanged. This is a test-compilation repair; it does not alter production resolver behavior.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverReadAtWindowNonblockingCancellationAfterBudgetLock|TestObjectResolverReadAtWindowNonblockingAdmissionPreservesQueuedWaiter)$' -count=1 -timeout=60s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the repaired `main`.


## 1072 — Release a partial external read reservation when admission returns an error

Added an integration regression for the `ReserveReadBytes` callback contract. A parent callback may return both a release function and an error; the resolver must not discard the returned lease merely because admission failed. The test verifies the callback's release function is invoked exactly once, ReaderAt is never called, the original callback error is preserved, and local byte-budget/read-slot accounting returns to zero.

No production change was required: `readAtWindowContext` already stores the returned release callback before evaluating the callback error, then runs the common cleanup path. The new test locks down that behavior against future regressions.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverExternalReadReservationErrorReleasesReturnedLease$' -count=1 -timeout=60s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.


## 1073 — Allow parent read-lease release callbacks to re-enter the resolver

The read-window cleanup deliberately returns the resolver's local byte budget and concurrency slot before invoking the external ReserveReadBytes release callback. This ordering is required because the parent callback may synchronously re-enter resolver work that needs the same local capacity.

Added TestObjectResolverReadLeaseReleaseCallbackCanReenterRead. It configures a resolver with exactly one read slot and a byte budget equal to one read window. Releasing the outer lease synchronously starts and releases a nested read from the parent callback. The test asserts both reads complete, both external reservations are released exactly once, and the local budget, waiter queue, and slot are empty afterward. No production change was needed; this test protects the existing re-entry-safe cleanup ordering.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadLeaseReleaseCallbackCanReenterRead$' -count=1 -timeout=60s
```

Runtime validation is pending a fresh user-provided root debug*.log run against the updated main. The currently available debug.log predates #1072 and #1073.


## 1074 — Scope panic-safe read-lease cleanup to each window attempt

Both readObject and resolveStreamLengthContext grow their read window and retry parsing in a loop. Their panic-safe release defer was previously registered directly in the loop body, so every retry retained another release closure until the whole resolver call returned, even though the corresponding lease had already been released explicitly. This unnecessarily extended the lifetime of external release callback closures across all later retries.

Moved each panic-safe defer into a small per-attempt function scope. The lease is still held throughout parsing and, for ordinary objects, token/stream detachment; it is released on every return and panic before the loop proceeds. The existing panic-preservation helper remains in use, and no read-budget or cancellation semantics were intentionally changed.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverReadAtWindowPanicReleasesAllReservations|TestObjectResolverReadLeaseCallbacksCannotLeakLocalBudgetOnPanic|TestObjectResolverReadLeaseReleasePanicIsNotRetried)$' -count=1 -timeout=60s
```

Then run the syntax package suite:

```sh
go test ./internal/syntax -count=1 -timeout=120s
```

Runtime validation is pending fresh user-provided root debug*.log results for commit c75abdc.


## 1075 — Observe cancellation triggered while releasing a read-window lease

Added `TestObjectResolverReadLeaseReleaseCancellationPreventsPublication` with separate indirect-object and indirect-stream-length cases. Each external `ReserveReadBytes` release callback cancels the active context while the per-attempt cleanup runs. Both resolver paths must then return `context.Canceled` with a zero result, release the external lease exactly once, and leave local byte accounting, waiter queues, and read slots empty.

This covers the cancellation boundary immediately after the #1074 per-attempt lease cleanup and before publishing parsed object/length results. It does not depend on timing or sleeps.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadLeaseReleaseCancellationPreventsPublication$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.


## 1076 — Release read reservations when the post-I/O context check panics

The read-window helper previously marked its cleanup defer as completed immediately after `ReaderAt` returned. It then called the external context's `Err()` method before returning the lease callback. If that context method panicked, control never transferred the lease to the caller, while the completed flag suppressed deferred cleanup; the read slot, local byte reservation, and external reservation could therefore leak.

Moved the ownership-transfer marker to the return paths that actually hand the release callback to the caller. Until then, the helper's panic cleanup retains responsibility for the lease. Added `TestObjectResolverReadAtWindowContextPanicAfterReaderAtReleasesLease`, which measures the normal context-check count, injects a panic at the post-`ReaderAt` check, and verifies exactly-once external release plus zero local accounting and slots.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowContextPanicAfterReaderAtReleasesLease$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.


## 1077 — Keep read-budget admission mutex safe when Context.Err panics

The blocking source-read budget admission path called the caller-provided context's `Err()` method while holding the budget mutex, then relied on manual unlocks. A custom Context that panicked at this locked cancellation check could therefore leave the mutex permanently locked and stall all later budget operations.

Moved the locked admission decision into a small closure with deferred unlock, preserving the atomic cancellation check, FIFO waiter admission, and immediate-reservation behavior. Added `TestSourceReadBudgetAcquireContextPanicDoesNotLeakMutex`, which injects a panic at the second `Err()` call and then proves a subsequent reservation and release can complete with zero residual accounting.

Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetAcquireContextPanicDoesNotLeakMutex$' -count=1 -timeout=60s
```

Runtime validation is pending fresh user-provided root `debug*.log` results.


## 1078 — Evaluate Context.Done before mutating the read-budget queue

The blocking read-budget path previously evaluated the caller-provided `Context.Done()` in its wait select after inserting a waiter. A custom context whose `Done()` panicked could therefore leave an unreachable waiter in the FIFO queue and block later reservations.

Capture the Done channel before entering admission, while no budget state has been mutated, then select on that captured channel. Added `TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter` to inject the panic and assert zero reserved bytes, zero queued waiters, and a successful subsequent reservation/release.

Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter$' -count=1 -timeout=60s
```

Runtime validation is pending fresh user-provided root `debug*.log` results.


### 1079. Preserve waiter admission ordering and release granted budget on context panic

- The #1078 attempt to call Context.Done() before queue admission prevented a panic leak, but it changed the observable ordering: custom contexts may block or signal from Done(), and existing cancellation-race tests rely on the waiter being queued before that callback is entered. The supplied debug.log showed six affected tests (including all 32 deadline-race iterations) timing out while observing zero queued waiters.
- Restore queue-before-Done() ordering. If Done() panics, remove the queued waiter and re-run FIFO grants; if a concurrent release already granted it, release the granted byte reservation before re-panicking. Also make the post-grant Context.Err() check panic-safe so a panic cannot leak a granted reservation.
- Add a regression for the post-grant Err() panic, retaining the existing Done() panic regression as a queue-cleanup test.
- Validation: the supplied root debug.log confirms go vet ./... passed, the #1078 focused test passed, but the full syntax package failed in six waiter-ordering tests. The #1079 correction and regressions are committed to main; runtime validation is pending fresh user-provided root debug*.log results.


### 1080. Verify read-budget cleanup when Context.Done panics after a concurrent grant

- The #1079 cleanup has two distinct ownership paths: remove a waiter that remains queued, or release its byte reservation if a concurrent release has already granted it. The existing Done-panic regression covers only the queued path.
- Add a deterministic race regression whose custom Context.Done() blocks after the waiter is visible, lets another goroutine grant the reservation, and then panics. Require the panic to propagate while the granted reservation is returned exactly once, the queue is empty, and a subsequent acquisition succeeds.
- Validation: regression committed to main; runtime validation is pending a fresh user-provided root `debug*.log` run. The available `debug.log` predates #1079 and #1080 and records the #1078 ordering regression.


### 1081. Make the queued Done-panic regression deterministic

- The #1079 queue-before-callback behavior was correct, but the existing `TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter` used an immediately panicking `Done()`. Its waiter-polling helper could therefore observe the queue only if the test goroutine happened to be scheduled first; the fresh debug.log showed the test consistently losing that race and timing out with zero waiters.
- Give the test context an explicit entry signal and panic gate. The test now observes the waiter in the queue, confirms `Done()` has been entered, and only then releases the injected panic. This verifies the intended ordering and cleanup without relying on scheduler timing.
- Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetAcquireDonePanicDoesNotQueueWaiter$' -count=1 -timeout=60s
```

- Then run `go test ./internal/syntax -count=1 -timeout=120s` and `go test ./... -count=1 -timeout=300s`. Runtime validation is pending a fresh user-provided root `debug*.log` run against this commit.


### 1082. Release source-read slots when budget admission panics

- `readAtWindowContext` acquired a resolver read-slot token before calling `sourceReadBudget.acquire` or `tryAcquire`. Those budget methods invoke caller-provided Context methods and correctly clean up their own waiter/reservation state on panic, but the panic bypassed the caller's ordinary budget-error branch. The already-acquired read-slot token could therefore remain occupied permanently.
- Add a narrow deferred cleanup around budget admission. It returns the read slot only if admission exits by panic; normal success and error paths retain their existing lease ownership and release behavior.
- Add `TestReadAtWindowReleasesSlotWhenBudgetContextDonePanics`, which holds the aggregate byte budget, blocks a queued context in `Done()`, injects a panic, and verifies the slot is returned, the existing byte reservation remains intact, the waiter queue is empty, and a subsequent read succeeds.
- Focused validation:

```sh
go test ./internal/syntax -run '^TestReadAtWindowReleasesSlotWhenBudgetContextDonePanics$' -count=1 -timeout=60s
```

- Then run `go test ./internal/syntax -count=1 -timeout=120s` and `go test ./... -count=1 -timeout=300s`. Runtime validation is pending a fresh user-provided root `debug*.log` run against this commit.


### #1082 follow-up. Exercise the budget callback rather than the slot callback

- The first supplied debug.log run showed the new regression timing out before a budget waiter was queued. Inspection identified a test-harness mistake: readAtWindowContext itself calls Context.Done() in its read-slot select, before sourceReadBudget.acquire queues a waiter. The test context panicked on that first call, so it never reached the budget admission path under test.
- Change the custom context to return a nil Done channel on the first call (allowing read-slot admission) and block/panic on the second call, which is invoked by sourceReadBudget.acquire only after its waiter is visible. The regression continues to verify that the resolver slot is returned and the pre-existing byte reservation and waiter state remain correct.
- The updated regression is committed directly to main. Runtime validation remains pending a fresh root debug*.log run against the updated main head.


### #1083. Release a source read lease when the post-read Context.Err check panics

- Audit of the resolver's read-window ownership found a second panic boundary after `readAtWindowContext` successfully returns its lease. `readObject` immediately calls the caller-provided `Context.Err()` before entering the parser's existing panic-safe lease scope. If that method panics, both the resolver read slot and aggregate byte reservation remain held.
- Add `contextErrPreservingReadLease` around this post-read check. It preserves the original Context panic while releasing the acquired read lease; ordinary cancellation and error handling retain their existing release behavior.
- Add `TestReadObjectReleasesWindowWhenPostReadContextErrPanics`, using a ReaderAt that marks completion and a Context that panics specifically on the post-window check. The regression verifies the original panic and confirms zero remaining bytes, waiters, and read slots.
- The prior #1082 corrected regression is now validated by the supplied `debug.log`: `go vet ./...`, the focused test, `go test ./internal/syntax -count=1 -timeout=120s`, and `go test ./... -count=1 -timeout=300s` all passed on `ce7302f`.
- #1083 runtime validation is pending a fresh user-provided root `debug*.log` run against the new code.


## #1083 validation update

The supplied root `debug.log` was read in full. It records a pull from `29737dfa` to `a66bd19f`, followed by successful `go vet ./...`, the focused #1083 regression, the complete `internal/syntax` suite, and the complete repository suite across all seven packages. This validates #1083 at `a66bd19f8550ecfcaa8d5c7aec19489a6e6e8835`; it does not validate later commits.

## #1084 — Release indirect stream-length read leases when Context.Err panics

An audit of the nested indirect `/Length` read path found the same ownership gap previously fixed in `readObject`: `resolveStreamLengthContext` called the caller-provided `Context.Err()` immediately after `readAtWindowContext` returned its lease. A panic there occurred before the parser's existing panic-safe release scope, permanently retaining the read slot and aggregate byte reservation.

Added `TestResolveStreamLengthReleasesWindowWhenPostReadContextErrPanics`. It uses the existing completed-ReaderAt and post-read panic context fixtures, exercises the indirect stream-length resolver directly, and asserts that the original panic propagates, the external read lease is released exactly once, and byte accounting, waiter count, and read slots all return to zero.

Wrapped the post-read context check with `contextErrPreservingReadLease`, matching the ordinary-object path: normal cancellation still releases the lease and returns the context error; a panic releases the lease and re-panics the original value.

Focused validation:

```sh
go test ./internal/syntax -run '^TestResolveStreamLengthReleasesWindowWhenPostReadContextErrPanics$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.


## #1084 validation update

The supplied root `debug.log` was read in full. It records a pull from `3250abac` to `08bbda93`, then exit 0 for the focused `TestResolveStreamLengthReleasesWindowWhenPostReadContextErrPanics` regression, `go vet ./...`, the uncached syntax package suite, and the uncached full repository suite across all seven packages. This validates #1084 at `08bbda93539c67e3096056e16acf339514fc0ff9`.

## #1085 — Never invoke caller Context methods while holding the resolver mutex

A further audit of `resolveContextAttempt` found three calls to caller-provided `Context.Err()` while `r.mu` was held: the second admission check, the cache-hit publication check, and the final cache/in-flight publication check. A custom Context is arbitrary caller code and may panic. A panic during admission or cache-hit handling left `r.mu` locked; a panic during final publication was worse because the existing producer panic-recovery defer attempted to reacquire the same mutex, deadlocking recovery itself.

Changed the admission path to rely on its initial cancellation check before taking `r.mu`. Cache-hit handling now moves the LRU entry and unlocks before checking the caller context. Final publication observes the context immediately before taking `r.mu`, then performs only internal state changes while locked. This removes all caller-provided Context method calls from the resolver mutex critical sections.

Added `TestResolveContextUnlocksResolverWhenContextErrPanicsDuringAdmission` to inject a panic at the former second admission check and prove a later resolve can proceed. Added `TestResolveContextUnlocksResolverWhenContextErrPanicsDuringCacheHit` to prime the cache, inject a panic at the former cache-hit check, and prove `Close` can acquire the mutex. Added `TestResolveContextUnlocksResolverWhenContextErrPanicsDuringPublication` to inject a panic after cache reservation, verify the original panic propagates through producer cleanup, and prove `Close` can acquire the resolver mutex afterward.

Focused validation:

```sh
go test ./internal/syntax -run '^TestResolveContextUnlocksResolverWhenContextErrPanics(DuringAdmission|DuringCacheHit|DuringPublication)
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.
 -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the updated `main`.


## #1085 validation review and admission-ordering correction

The supplied root `debug.log` was enumerated as the only `debug*.log` file and read in full. It records a pull to `e7460b6c7cec6e2efcff6e6b247fd6f01729a3c0`, which is the code baseline for the run; the current main later advanced with a log-only commit. On that baseline, `go vet ./...` and the three focused resolver Context.Err panic/mutex regressions passed. However, `go test ./internal/syntax` and `go test ./...` failed with a broad set of waiter-admission/in-flight synchronization failures, plus two tests whose expected Context.Err call counts still included the second admission checkpoint. All six other packages passed in the full repository run.

The failure analysis showed that removing the second admission Context.Err checkpoint changed more than the panic boundary: it removed an observable ordering point between a waiter entering resolver admission and a producer publishing its in-flight result. Restore that checkpoint without invoking caller code under the resolver state mutex by introducing a separate `admissionMu`. Admission holds this gate while it performs the second Context.Err check and inspects/joins or creates the in-flight state; publication takes the same gate before its final Context.Err check and state publication. Both paths release the gate with deferred cleanup, and `r.mu` remains limited to internal state access. This preserves waiter-before-publication ordering while allowing a Context panic to unwind without stranding either mutex.

The correction is committed directly to `main` as `7dfe012b062657e9cb73d45e567ae7d99a05d49c`. The two call-count assertions in `resolver_test.go` were clarified to describe the serialized admission checkpoint rather than a locked admission check. Runtime validation of this correction is pending a fresh user-provided root `debug*.log` run; the previous failing log does not validate this new commit.


### #1085 regression checkpoint refinement

The resolver admission-ordering correction restores the second Context.Err call under the new admission gate. Accordingly, the panic fixture now accepts an explicit panic checkpoint: the admission regression injects at check two, while the cache-hit regression injects at check three (after initial and serialized admission), so the tests exercise distinct paths rather than both panicking during admission. The publication-panic regression now performs a successful background-context Resolve after the injected panic and before Close; this verifies that deferred cleanup released `admissionMu` as well as the state mutex. The waiter synchronization comments were updated to describe the admission gate rather than claiming that caller code runs under `r.mu`. These test-only refinements are committed to `main`; no new runtime test result is available yet.


## #1086 — Keep object-stream Context checkpoints outside publication mutexes

- A follow-up audit found two remaining caller-controlled Context.Err() calls inside shared publication critical sections: decoded /ObjStm publication held r.mu, and parsed object-stream header publication held call.headerMu. A custom Context panic at either point could deadlock panic cleanup because the cleanup path must reacquire the same mutex to remove the in-flight record, wake waiters, and release retained budget.
- Move each final cancellation checkpoint immediately before acquiring its publication mutex. Preserve cancellation precedence at the pre-publication boundary while keeping all caller Context methods outside the state/header locks.
- Add deterministic regressions for both publication paths. The decoded-stream test injects a panic at the former in-lock checkpoint and requires successful completion without an extra Context call. The header test measures the normal checkpoint count, injects a panic at the final pre-lock checkpoint, and verifies the builder marker and header-memory reservation are cleaned up.
- Correct an existing admission-panic regression assertion whose expected panic string did not match its injected message; the previous assertion would fail even when the intended panic propagated correctly.
- Validation: source and test changes committed to main; local runtime validation is pending. The available execution container has Go 1.23.2 (the repository requires Go 1.26) and no checkout; git clone https://github.com/jilieryuyi/go-pdf.git /tmp/go-pdf failed because the container could not resolve github.com. No test or vet pass is claimed. Run the focused resolver panic tests, the internal/syntax package, the full suite, and go vet ./... from the repository checkout with Go 1.26 or newer.


## #1087 — Restore compilation after resolver cache variable shadowing

The supplied root `debug.log` was enumerated as the only root-level `debug*.log` file and read in full. The latest run attempted `go vet ./...`, the focused resolver panic regressions, the complete `internal/syntax` package, and `go test ./...`; all were blocked at compilation by two errors in `resolver.go`: the local result variable `cachedObject` shadowed the package-level `cachedObject` cache-entry type, making the type assertion invalid at both cache-hit and publication paths.

Rename the local result variable to `cachedValue`, retaining the cache-entry type assertion and all resolver behavior. This is a compile-only name-resolution correction; it does not alter admission, publication, cancellation, or cache ownership semantics.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestResolveContextUnlocksResolverWhenContextErrPanics(DuringAdmission|DuringCacheHit|DuringPublication)|TestAcquireDecodedObjectStreamDoesNotCallContextUnderResolverMutex|TestAcquireObjectStreamHeaderContextPanicDoesNotDeadlockPublicationCleanup)$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
go vet ./...
```

The source correction is committed to `main`; runtime validation remains pending a fresh user-provided root `debug*.log` run against the corrected commit.


## #1088 — Preserve cancellation across publication-lock contention without calling Context under lock

The supplied root `debug.log` was enumerated as the only root-level `debug*.log` file and read in full. The focused panic regressions and `go vet ./...` passed after #1087, but the syntax and full suites exposed cancellation regressions: resolver publication and object-stream header builders could pass their final Context checkpoint, block waiting for the publication mutex, then publish success after cancellation. Several header cancellation-count assertions also exposed the missing post-contention checkpoint.

For resolver result publication (`r.mu`), decoded object-stream publication (`r.mu`), and parsed header publication (`call.headerMu`), retain the pre-contention cancellation check, briefly acquire and release the publication mutex, then perform a second Context.Err check before reacquiring the mutex for the actual state publication. The resolver result path keeps `admissionMu` held across this sequence so waiter admission remains ordered with publication. This observes cancellation that occurs while waiting for the mutex while ensuring caller Context code never executes with the state mutex held; a Context panic can still unwind into cleanup safely.

Update deterministic tests for cancellation while waiting on the resolver, decoded-stream, and header publication locks, and update the expected header checkpoint counts. The decoded-stream panic regression now asserts that the additional final Context checkpoint remains outside the resolver mutex. The validation-failure precedence regression also exercises the post-contention checkpoint.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverHonorsCancellationWhileWaitingForPublicationLock|TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantReleasesReservation|TestObjectStreamHeaderBuilderCancellationAfterParseBeforePublicationReleasesReservation|TestObjectStreamHeaderBuilderCancellationDuringHeaderScanReleasesReservation|TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantAndResolverClose|TestObjectStreamHeaderBuilderHonorsCancellationWhileWaitingForPublicationLock|TestDecodedObjectStreamBuilderHonorsCancellationWhileWaitingForPublicationLock|TestObjectStreamHeaderBuilderCancellationOverridesValidationFailure|TestAcquireDecodedObjectStreamDoesNotCallContextUnderResolverMutex|TestAcquireObjectStreamHeaderContextPanicDoesNotDeadlockPublicationCleanup)$' -count=1 -timeout=60s
```

Then run the complete syntax package, full repository suite, and `go vet ./...`. Runtime validation of #1088 is pending a fresh root `debug*.log` run against the current main head.


## #1089 — Correct publication-checkpoint regression expectations

The supplied root `debug.log` was enumerated as the only `debug*.log` file and read in full. `go vet ./...` passed, while the focused resolver tests, `internal/syntax`, and the full suite failed in five regressions. Four object-stream-header tests expected three publication Context checkpoints even though the implementation has two: the pre-contention check after parsing and the post-contention check after briefly acquiring/releasing `headerMu`. The observed counts (6, 9, 8, and 6) match the cancellation checkpoint plus those two publication checks; update the assertions/comments accordingly.

The decoded object-stream panic regression injected its panic on the seventh (final post-contention) Context.Err call but incorrectly treated any recovered panic as a failure. The intended behavior is to propagate that injected panic while allowing the panic-cleanup path to reacquire `r.mu`, remove the unpublished call, and finish without deadlock. Assert the exact injected panic value, retain the timeout, and then verify the resolver state mutex remains usable and no decoded-stream call is retained.

These are regression expectation corrections; no production synchronization change is justified by this log. Runtime validation of the corrected tests remains pending a fresh user-provided root `debug*.log` run.


## #1090 — Align header cancellation assertions with observed checkpoints

The latest supplied root `debug.log` is the only root `debug*.log` file and was read in full (7,329 bytes). `go vet ./...` passes. The focused resolver tests, syntax package, and full repository suite each fail only at four header-cancellation count assertions: observed `Context.Err` counts are 6, 9, 8, and 6, while the assertions still expected 7, 10, 9, and 7. The previous #1089 edit changed the explanatory text to two publication checkpoints but left the numeric expectations unchanged. Update those four expected values to 6/9/8/6. The decoded-object-stream publication panic regression no longer appears among failures, so the supplied run validates that correction. This is a test-only correction; no production code change is indicated. Runtime validation after this commit is pending a fresh user-provided root `debug*.log` run.

Focused command:

```sh
go test ./internal/syntax -run '^(TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantReleasesReservation|TestObjectStreamHeaderBuilderCancellationAfterParseBeforePublicationReleasesReservation|TestObjectStreamHeaderBuilderCancellationDuringHeaderScanReleasesReservation|TestObjectStreamHeaderBuilderCancellationAfterBudgetGrantAndResolverClose)$' -count=1 -timeout=60s
```

Then run:

```sh
go test ./internal/syntax -count=1 -timeout=120s
go test ./... -count=1 -timeout=300s
go vet ./...
```

## #1090 validation update

The latest root `debug.log` was enumerated as the only file matching `debug*.log` and read in full (2,167 bytes). It records a successful fast-forward pull from `2454316` through the three #1090 commits, then exit 0 for `go vet ./...`, the four focused object-stream-header cancellation regressions, the uncached `internal/syntax` package, and the uncached full repository test suite across all seven packages. This validates the #1090 test-expectation correction at `b9f2ac1507a72a0b74526b58bbe151fb8c981924`. The subsequent `917130f47e0f86844a263fc6242f881c6e7a4af8` commit adds only this user-provided test log; it does not change source or test code.

## #1091 — Preserve cancellation across Flate decoder initialization

A review of the object-stream decode path found that `zlib.NewReader` could return a format error without a post-initialization context check. If cancellation became observable during that call, the decoder error incorrectly won over cancellation. Check `ctx.Err()` immediately after initialization and before handling its error; close a non-nil reader if cancellation wins. Add a deterministic regression using an invalid zlib header and a context that cancels on the post-initialization checkpoint.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodeObjectStreamDataCancellationOverridesDecoderInitializationError$' -count=1 -timeout=30s
```

Then run `go test ./internal/syntax -count=1 -timeout=120s`, `go test ./... -count=1 -timeout=300s`, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run.


## #1091 validation update

The latest user-provided root `debug.log` was enumerated as the only file matching `debug*.log` and read in full (2,154 bytes). It records a fast-forward update to `8691fc34`, followed by successful exit status for the focused Flate decoder-initialization cancellation regression, uncached `internal/syntax` tests, uncached `go test ./...` across all seven packages, and `go vet ./...`. This validates the #1091 implementation and regression at `8691fc34`. The later `4829565` commit adds only the supplied test log; no source or test change after the validated head was observed.


## #1092 — Preserve cancellation across Flate decoder close

Review of the Flate decode error path found that `reader.Close()` ran before read/close errors were returned, but no context check followed it on those error paths. Cancellation arriving during decoder finalization could therefore lose to a checksum/read or close diagnostic. Check cancellation immediately after Close and before publishing either diagnostic. Add a deterministic corrupted-Adler-32 regression that measures the uncanceled error path and cancels at the new post-close checkpoint. Focused runtime validation is pending a fresh root `debug*.log` result.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodeObjectStreamCancellationOverridesReadErrorDuringDecoderClose$' -count=1 -timeout=30s
```


## #1092 — Correct the post-close cancellation regression checkpoint

The supplied root `debug.log` shows that the corrupted-checksum regression still returns the zlib checksum error instead of `context.Canceled`. Inspection found an off-by-one in the test fixture: the baseline context count already includes the post-close `Err()` checkpoint, so setting `cancelAt` to `baseline.checks + 1` cancels after that checkpoint rather than at it. Set `cancelAt` to `baseline.checks` and assert the same exact count. This is a test-only correction; the production post-close cancellation check is present. Runtime validation is pending a fresh user-provided root `debug*.log` run.

Focused validation:

```sh
go test ./internal/syntax -run '^TestDecodeObjectStreamCancellationOverridesReadErrorDuringDecoderClose$' -count=1 -timeout=30s
```

## #1093 — Give cancellation precedence after indirect stream-length resolution

The context-aware indirect-object parser invokes a caller-supplied stream-length resolver for indirect /Length values. If that callback returns an error after the caller has canceled, the parser previously returned the wrapped resolver diagnostic without checking cancellation. Check ctx.Err() immediately after the callback and before interpreting either its error or resolved number. Add a deterministic regression whose resolver cancels the context and returns a sentinel error; the parser must return context.Canceled and no partial object. Runtime validation is pending a fresh user-provided root debug*.log run.

Focused validation:

```sh
go test ./internal/syntax -run '^TestParseIndirectObjectContextCancellationOverridesStreamLengthResolverError$' -count=1 -timeout=30s
```

## #1094 — Verify cancellation after successful stream-length resolution

The #1093 parser checkpoint checks `ctx.Err()` immediately after the caller-provided indirect `/Length` resolver returns, before either its error or resolved value is consumed. The #1093 regression covered the resolver-error case, but did not isolate the successful-value path. Add a deterministic regression where the resolver cancels the context and returns a valid length with no error; parsing must return `context.Canceled` and a zero `IndirectObject` before accepting the stream payload.

Focused validation: `go test ./internal/syntax -run '^TestParseIndirectObjectContextCancellationOverridesResolvedStreamLength$' -count=1 -timeout=30s`.

Runtime validation is pending the next user-provided root `debug*.log` run.

## #1095 — Check cancellation before publishing a resolved object graph

`ReferenceResolver.ResolveObjectContext` checked cancellation at entry and recursively during traversal, but returned a successful graph directly from `walkContext` without a final publication check. A cancellation observed after the final primitive/container visit could therefore still yield a successful result. After a successful walk, check `ctx.Err()` immediately before returning the expanded graph; preserve traversal errors unchanged.

Add a deterministic regression that measures the successful traversal's context-check count, then injects cancellation at the new final publication check. Assert `context.Canceled` and a nil graph.

Focused validation: `go test ./internal/syntax -run '^TestReferenceResolverChecksCancellationBeforePublishingResolvedGraph$' -count=1 -timeout=30s`.

Runtime validation is pending the next user-provided root `debug*.log` run.

## #1095 validation correction — Remove undeclared test helper dependency

The first user-provided validation run after #1095 found that the new regression referenced `reflect.DeepEqual` without importing `reflect`, causing the syntax package to fail compilation and `go vet` to fail. Replace that assertion with a direct `Array` type/length/element check, avoiding an unnecessary import and preserving the test's intended baseline verification. The initial #1095 run is a failure, not a passing validation; rerun the focused test, syntax package, full uncached suite, and vet against this correction.

Focused validation: `go test ./internal/syntax -run '^TestReferenceResolverChecksCancellationBeforePublishingResolvedGraph$' -count=1 -timeout=30s`.

## #1095 validation correction — Trigger cancellation on the final publication check

The next user-provided `debug.log` confirms the missing `reflect` dependency is fixed and `go vet ./...` passes, but the focused regression still fails because it receives nil instead of `context.Canceled`. The cancellation test context returns `context.Canceled` only when its Err-call count is greater than `cancelAfter`. The baseline count already includes the final publication check, so setting `cancelAfter` to `baseline.checks` cancels one check too late. Set it to `baseline.checks - 1`, and assert the canceled run stops exactly at `baseline.checks`. This corrects the fixture to cancel on the final publication checkpoint; production behavior remains unchanged. The new run must verify the focused test and full suite.

Focused validation: `go test ./internal/syntax -run '^TestReferenceResolverChecksCancellationBeforePublishingResolvedGraph$' -count=1 -timeout=30s`.

## #1096 — Preserve cancellation precedence on container node-budget failures

Reviewing the adjacent `ReferenceResolver.walkContext` paths found that Array and Dictionary branches returned `ensureChildNodeBudget` errors immediately. If the caller canceled after the walk-entry check but before the preflight failure was returned, the resource-limit diagnostic could mask cancellation. On a failed container preflight, recheck `ctx.Err()` and return cancellation when observable; otherwise preserve the original budget error. Add deterministic Array and Dictionary regressions that cancel precisely at this error boundary and assert a nil result.

Focused validation: `go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesContainerNodeBudgetError$' -count=1 -timeout=30s`.

Runtime validation is pending the next user-provided root `debug*.log` run.


## #1096 validation correction — Restore Dictionary cancellation precedence

The supplied root `debug.log` was the only matching `debug*.log` file. It records that the #1096 Array cancellation subtest passed, but the Dictionary subtest returned the node-budget diagnostic instead of `context.Canceled`; the focused test, uncached syntax package, and uncached full suite therefore failed. Inspection of the exact committed source showed that the cancellation recheck had been added to the Array preflight failure branch but was missing from the Dictionary branch, despite the original change description claiming both were covered. Add the same post-preflight `ctx.Err()` check to Dictionary, preserving the budget error when the context remains active. The existing table-driven regression already covers both container types and requires no fixture changes.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesContainerNodeBudgetError$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and `go vet ./...`. Runtime validation of this correction is pending a fresh user-provided root `debug*.log` run.


## #1097 — Prefer cancellation over reference traversal limit errors

The #1096 validation log confirms that the Array and Dictionary child-node preflight cancellation regression, the uncached syntax package, the uncached seven-package repository suite, and `go vet ./...` all pass. A follow-up audit of `ReferenceResolver.walkContext` found the same error-precedence gap at the remaining traversal limits: node count at walk entry, indirect-reference depth, direct Array/Dictionary/Stream depth, and indirect-reference count. Each limit branch now performs a final context check before returning its limit diagnostic, using a small shared helper; active contexts retain the original diagnostic. Added a table-driven regression for all six paths, asserting cancellation and no partial object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesTraversalLimitErrors$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run.

## #1098 — Preserve cancellation precedence on copy and token-metadata budget failures

A follow-up audit of `ReferenceResolver.walkContext` found that copy-budget and token-metadata-entry-budget failures could still mask cancellation. This affected Stream data copies, Stream token metadata byte copies, token metadata entry reservations, and Name/String byte copies. Each failed reservation now checks the caller context before returning its budget diagnostic, reusing the traversal-limit precedence helper. Existing error wrapping is preserved for the two copy paths that add operation context.

Added a deterministic regression covering all five failure paths. Each case cancels exactly at the post-reservation-failure checkpoint and asserts `context.Canceled`, a nil partial result, and the exact context-check count.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesCopyAndMetadataBudgetErrors$' -count=1 -timeout=30s
```

Then run the uncached syntax package, the uncached full repository suite, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run against the resulting main commit.

## #1099 — Preserve cancellation precedence for source-read budget admission failures

Audited `sourceReadBudget.tryAcquire` and `sourceReadBudget.acquire`. Both checked cancellation before validating a request, but invalid-size errors could return without a final context check. The nonblocking capacity failure and the hard waiter-queue limit had the same race after their locked context checkpoint. These resource-admission diagnostics could therefore mask cancellation arriving at the failure boundary.

Added `sourceReadBudgetContextError` and applied it only after releasing the budget mutex, preserving the rule that caller-provided Context methods are never invoked while the budget lock is held. Both acquisition paths now prefer cancellation for invalid-size failures; `tryAcquire` also does so for exhausted capacity/queued waiters, and `acquire` does so for a full waiter queue. Context errors detected inside the critical section remain unchanged.

Added deterministic coverage for both invalid-size paths, exhausted nonblocking capacity, and the hard waiter-queue limit. The tests also verify the cancellation checkpoint count.

Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetCancellationOverridesAdmissionErrors$' -count=1 -timeout=30s
```

Runtime validation is pending a fresh user-provided root `debug*.log` run against the resulting main commit.

## #1100 — Verify canceled source-budget waiters release FIFO backpressure

A concurrency audit of sourceReadBudget.acquire, grantWaitersLocked, and release checked the competing grant/cancellation paths. The implementation removes an ungranted canceled waiter while holding the budget mutex, then immediately retries FIFO grants; a waiter already granted is instead returned through the single reservation-release path. The existing grant/deadline and Context.Done-panic regressions cover the granted-reservation races, but did not verify that canceling an ungranted head waiter unblocks a smaller request queued behind it.

Add a deterministic regression that holds the full budget, queues an ungrantable head request followed by a smaller request, cancels the head, and then releases the held reservation. Assert that the head returns context.Canceled, the following waiter is granted, and both the reservation count and waiter queue return to zero after release. No production synchronization change was needed: the reviewed lock-protected removal and grant logic already implements the required ownership transfer.

Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetCanceledHeadWaiterUnblocksFollowingWaiter$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and go vet ./.... Runtime validation is pending a fresh user-provided root debug*.log run against the resulting main commit.

## #1101 — Preserve cancellation precedence for invalid source read windows

An audit of the source-read entry point found that readAtWindowContext validated the requested window size before checking the caller context. A canceled request with a zero or negative size therefore returned an argument diagnostic instead of context.Canceled, unlike the source-read budget admission paths and subsequent I/O boundaries.

Move the initial context checkpoint ahead of window-size validation, while retaining nil-context rejection as the first guard. Add a regression for canceled zero-length and negative-length requests; both cases assert cancellation, an empty result, and no retained read slots or byte-budget reservations.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowCancellationOverridesInvalidSize$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and go vet ./.... Runtime validation is pending a fresh user-provided root debug*.log run against the resulting main commit.


## #1102 — Preserve cancellation precedence when a nonblocking read slot is unavailable

A follow-up audit of `readAtWindowContext` found that nested/non-waiting reads returned the concurrent-read-slot admission diagnostic immediately when the slot channel was full. Cancellation arriving after the initial context checkpoint but before that rejection could therefore be masked. Recheck `ctx.Err()` at the nonblocking slot-rejection boundary and preserve the existing slot diagnostic when the context remains active.

Add a deterministic regression that occupies the only slot, cancels at the rejection-boundary context check, and verifies that the request returns `context.Canceled`, does not call `ReaderAt`, and leaves the pre-existing slot untouched with no byte-budget reservation or waiter leak.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowNonblockingSlotRejectionPrefersCancellation$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run against the resulting main commit.


## #1103 — Recheck cancellation after source-read budget admission fails

A race remained between the source-read budget helper's final context check and the caller handling its returned admission error. Cancellation becoming observable in that interval could still be masked by the aggregate byte-budget diagnostic. After releasing the read slot on a failed budget admission, recheck the caller context before returning the budget error.

Add a deterministic nonblocking-read regression that fills the aggregate budget and makes the context become canceled exactly at the caller's post-admission error boundary. Assert cancellation wins, no source read starts, the transient read slot is returned, and the pre-existing byte reservation remains untouched until explicitly released.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadAtWindowBudgetRejectionPrefersLateCancellation$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run against the resulting main commit.


## #1104 — Keep caller Context checks outside source-budget locks

A concurrency audit found that `sourceReadBudget.tryAcquire` and `acquire` invoked caller-provided `Context.Err()` while holding the budget mutex. A custom context whose `Err` method re-enters the same budget could deadlock, and this violated the resolver's broader rule that caller code must not run under internal state locks.

Move the post-admission cancellation check outside the mutex. If cancellation is observed after an immediate reservation is granted, roll that reservation back before returning the context error. The rollback helper also releases the reservation if a custom `Context.Err()` panics. Queued waiter cancellation continues to use the existing lock-protected removal/grant protocol, with context methods invoked after unlocking.

Added regressions for both `tryAcquire` and `acquire`: one verifies the post-admission context check can acquire the budget mutex, and another cancels at that checkpoint and asserts the granted bytes are returned with no queued waiter.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestSourceReadBudgetChecksContextOutsideMutex|TestSourceReadBudgetRollsBackGrantOnPostAdmissionCancellation)$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and `go vet ./...`. Runtime validation is pending a fresh user-provided root `debug*.log` run against the resulting main commits.


### #1104 follow-up — Preserve admission and post-grant checkpoints

The first user-provided validation run exposed that removing the in-lock context check also shifted the established cancellation checkpoints for queued waiters, while `tryAcquire` still retained an in-lock check. The implementation has been corrected: both admission methods now perform their relevant cancellation checks after releasing the budget mutex; queued `acquire` requests check immediately after becoming visible and again after grant. Cancellation or a panic at the post-admission queued check removes the waiter or returns a concurrently granted reservation. Budget-error paths retain a final cancellation recheck so existing error-precedence behavior remains intact.

The first #1104 validation run failed in `internal/syntax` and consequently in `go test ./...`; those failures are not considered resolved until a new user-provided log confirms the corrected commits.


The follow-up also adds `TestSourceReadBudgetAcquirePostAdmissionContextPanicRemovesWaiter`, which injects a panic at the post-admission queued-waiter checkpoint and verifies the queue is cleared, the pre-existing reservation is preserved, and later admission still works. The focused validation command now includes this regression.


Budget rejection checkpoints retain any cancellation error observed at the first post-lock check while performing the final boundary recheck, so even a non-sticky custom Context cannot have an observed cancellation discarded.

## #1104 — Validation complete

The latest user-provided root `debug.log` pulled the corrected source-budget implementation through `7b035c45`. It records successful, non-cached execution of the focused `TestSourceReadBudget` suite, the complete `internal/syntax` package, and the full seven-package repository suite, followed by a successful `go vet ./...`. This validates the lock-safe Context checks, immediate and queued post-admission cancellation rollback, preservation of observed cancellation at budget-error boundaries, and the queued post-admission Context panic cleanup regression. The earlier failed #1104 run against `a72bab18` remains documented above and is superseded by this successful run.

## #1105 — Cover a queued-waiter Context panic racing with a concurrent grant

The existing #1104 panic regression verifies cleanup when a queued waiter's post-admission `Context.Err()` panics while the waiter is still queued. A separate post-grant panic regression covers the later `Err()` checkpoint after the waiter has been granted. The narrow race between those checkpoints was not directly exercised: while the post-admission `Err()` callback is executing outside the budget mutex, a concurrent release can grant the waiter before that callback panics.

Add a deterministic gated-context regression. Hold the full budget, enqueue the waiter, block its post-admission `Err()` callback, release the original reservation so the waiter is granted, then allow the callback to panic. Assert panic propagation, exactly-once rollback of the concurrently granted reservation, an empty waiter queue, zero retained bytes, and successful subsequent admission. This is test-only; the existing cleanup helper already checks the waiter's granted state under the mutex and returns the reservation when necessary.

Focused validation:

```sh
go test ./internal/syntax -run '^TestSourceReadBudgetAcquirePostAdmissionPanicAfterConcurrentGrantReleasesReservation$' -count=1 -timeout=30s
```

Then run the `TestSourceReadBudget` focused suite and the uncached syntax package. The full repository suite and `go vet ./...` are recommended after the focused checks because this test exercises shared budget synchronization used by object and object-stream reads. Runtime validation is pending a fresh user-provided root `debug*.log` run against the test commit.

## #1106 — Prefer cancellation at the indirect-reference cycle error boundary

The reference graph walker checked cancellation at entry, then returned a cyclic-reference diagnostic immediately when it found the current indirect reference in the active recursion set. Cancellation arriving after the entry check but before that structural-error return could therefore be masked by the cycle error. Recheck the caller context at this error boundary and add a deterministic regression that cancels on the second check while walking an already-active reference. The test asserts `context.Canceled`, no partial object, and the exact boundary-check count. Existing cycle detection behavior remains unchanged when the context is active.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolver(CancellationOverridesCycleError|DetectsCycles)$' -count=1 -timeout=30s
```

Then run `go test ./internal/syntax -count=1 -timeout=120s`. The change is committed directly to `main`; runtime validation is pending a fresh user-provided root `debug*.log` run.


## #1107 — Prefer cancellation when an indirect-object lookup fails

A follow-up audit of the ReferenceResolver.walkContext reference branch found that a failed ObjectResolver.ResolveContext call was immediately wrapped and returned. If caller cancellation became observable after the object resolver produced its lookup/read diagnostic but before the error crossed the reference-walk boundary, the resolver diagnostic could mask cancellation. After removing the reference from the active-cycle set, recheck ctx.Err() before wrapping the lookup error. Preserve the original wrapped diagnostic when the context remains active.

Add a deterministic regression using a missing xref entry. First measure the context-check count for the ordinary lookup-error path, then cancel exactly at the additional post-lookup error-boundary check. Assert context.Canceled and no partial object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesObjectLookupError$' -count=1 -timeout=30s
```

Then run the uncached syntax package, full repository suite, and go vet ./.... Runtime validation is pending a fresh user-provided root debug*.log run against the resulting main commit.


## #1108 — Preserve cancellation at nested container error boundaries

The reference-walk audit found that Array and Dictionary branches wrapped child traversal errors immediately. Cancellation becoming observable after a child returned a structural/lookup error but before the parent returned its contextualized error could therefore be masked by the child diagnostic. Recheck ctx.Err() at each Array-element and Dictionary-value error boundary before wrapping; preserve the existing contextual error when the context remains active.

Add deterministic coverage for nil nested PDF objects in both container types, injecting cancellation exactly at the parent error boundary and asserting no partial object is returned.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesNestedObjectErrors$' -count=1 -timeout=30s
```

Runtime validation is pending a fresh user-provided root debug*.log run against the resulting main commit.


## #1107/#1108 — Correct cancellation-boundary regression checkpoints

The user-provided validation log against `25fe8617` showed that both new regressions reached cancellation but their exact-checkpoint assertions were off. In the nested Array/Dictionary cases, the walk-entry, container preflight, and child-entry checks must all remain active; cancellation is therefore injected at the fourth check, at the parent wrapper boundary. The lookup test already injects cancellation at the final lookup-error boundary using `baseline.checks - 1`; its expected observed count is `baseline.checks`, not one greater. Correct only these test thresholds/assertions; production behavior is unchanged. The earlier failed run remains recorded by the supplied debug log and is not validation of the correction.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestReferenceResolverCancellationOverrides(ObjectLookupError|NestedObjectErrors))$' -count=1 -timeout=30s
```

After the focused regressions pass, run `go test ./internal/syntax -count=1 -timeout=120s`, `go test ./... -count=1 -timeout=120s`, and `go vet ./...`. Runtime validation of the corrected tests is pending a fresh user-provided root `debug*.log`.


## #1109 — Preserve cancellation when Stream dictionary traversal fails

A follow-up audit found that the Stream branch propagated an error from walking its dictionary without checking the caller context at the Stream boundary. If a nested structural/limit error had already been produced and cancellation became observable before the Stream returned it, that error could mask cancellation. Recheck `ctx.Err()` when dictionary traversal fails, preserving the original error while the context remains active. Add a deterministic regression using a Stream whose dictionary exceeds the configured depth: the dictionary-level limit check succeeds, then cancellation is injected at the Stream propagation boundary. Assert `context.Canceled`, no partial object, and the exact check count.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestReferenceResolverCancellationOverrides(ObjectLookupError|NestedObjectErrors|StreamDictionaryError))$' -count=1 -timeout=30s
```

Runtime validation of #1107, #1108 checkpoint corrections, and #1109 is pending a fresh user-provided root `debug*.log`.


## #1110 — Preserve cancellation at the nil PDF object error boundary

The latest user-provided root `debug.log` validates the #1107 lookup-error boundary, #1108 Array/Dictionary nested-error boundaries, and #1109 Stream dictionary propagation boundary: the focused regressions, uncached syntax package, uncached seven-package repository suite, and `go vet ./...` all pass against `04da3a51`.

A subsequent audit of the remaining structural exits in `ReferenceResolver.walkContext` found that a nil object returned its diagnostic immediately after the walk-entry context check. Cancellation becoming observable between those operations could therefore be masked. Recheck `ctx.Err()` in the nil-object branch and add a deterministic regression that cancels at this exact error boundary, asserting `context.Canceled`, no partial object, and the exact check count. The unsupported-type branch is not externally constructible because the PDF Object interface has an unexported marker method; do not add an artificial test-only object type for it.

Focused validation:

```sh
go test ./internal/syntax -run '^TestReferenceResolverCancellationOverridesNilObjectError$' -count=1 -timeout=30s
```

Runtime validation of #1110 is pending a fresh user-provided root `debug*.log`.


### Follow-up correction — nested container error checkpoint after #1110

The next uncached syntax run exposed that #1110 added a cancellation check inside the nil-object branch. That check is reached before the Array/Dictionary wrapper check, so the #1108 regression's prior threshold now cancelled at the child nil-object boundary rather than at the parent wrapper boundary. Move cancellation injection one check later and assert the fifth check. This preserves the intended test: the child nil-object diagnostic is produced while active, then cancellation wins specifically when the parent wraps that diagnostic. The supplied log also confirms the new #1110 nil-object regression passes; the syntax/full suite failures were solely this stale #1108 checkpoint assertion, and vet passed.


### #1111 ObjectResolver closed-admission cancellation priority

Reviewing the ObjectResolver admission path found one remaining terminal error boundary: after the initial and admission context checkpoints, a resolver already observed as closed returned ErrObjectResolverClosed without a final cancellation check. Cancellation racing with that return could therefore be hidden by the closed-state diagnostic. The closed branch now rechecks ctx.Err() before returning ErrObjectResolverClosed. Added TestObjectResolverClosedAdmissionPrefersLateCancellation, which injects cancellation on that final boundary and verifies context.Canceled, exactly two Err checks, and no cache repopulation.

The latest supplied debug.log corresponds to commit 6f5f4d17 and confirms the preceding #1108/#1110 corrections pass uncached syntax tests, all seven packages, and go vet. #1111 has not yet been validated by a user-provided test log.


### #1112 Compressed object-stream lookup error cancellation priority

The latest root debug.log is based on commit 53d5eb25 and confirms #1111: the focused closed-admission regression, uncached syntax suite, uncached seven-package repository suite, and go vet all pass.

A further audit of readCompressedObject found that an error returned by the nested resolveContext call for the object-stream container was wrapped immediately. Cancellation becoming observable after the nested resolver's final publication check but before this wrapper could therefore be hidden by the container lookup diagnostic. The error propagation branch now performs a final ctx.Err() check before wrapping. Added TestObjectResolverCompressedContainerLookupErrorPrefersLateCancellation, which first measures the uncanceled nested lookup path, then injects cancellation at the exact parent propagation boundary and verifies context.Canceled, a zero object, and the exact check count.

Focused validation:

```sh
go test ./internal/syntax -run '^(TestObjectResolverCompressedContainerLookupErrorPrefersLateCancellation|TestObjectResolverCompressedXRefValidationPrefersCancellation|TestObjectResolverCompressedContainerTypePrefersCancellation|TestObjectResolverCompressedMetadataValidationPrefersCancellation)$' -count=1 -timeout=30s
```

Runtime validation of #1112 is pending a fresh user-provided root debug*.log.


### #1112 regression fixture correction

The first user-provided #1112 focused run exposed a test-fixture issue, not a production failure: the test described a nested object-stream lookup/read error but omitted object 9 from the xref table. The resolver correctly rejected the missing/non-in-use container before entering the nested `resolveContext` call, so the intended outer error-wrapping checkpoint was never reached. The fixture now supplies object 9 as an in-use entry at offset 1 beyond the one-byte source, forcing the nested resolver down its actual read-error path. The cancellation threshold remains measured from the uncanceled baseline, with one additional check targeting the outer propagation boundary. The corrected regression has not yet been rerun.


## 1086 — Correct the compressed-container late-cancellation checkpoint

The supplied root `debug.log` records that `TestObjectResolverCompressedContainerLookupErrorPrefersLateCancellation` failed with the nested structural error `object 9 offset 1 is outside file`; the context wrapper observed five checks while the test targeted check six. Inspection of `readCompressedObject` and `resolveContextAttempt` shows that the nested resolver's final publication check is followed by the outer compressed-container error-propagation check, and the latter is already the fifth check on the baseline error path. There is no sixth check on this failing path. The regression therefore targeted one check beyond the actual propagation boundary.

Correct the deterministic threshold from `baselineCtx.checks + 1` to `baselineCtx.checks`, so cancellation occurs exactly at the outer error-propagation check. Keep the baseline assertion that the uncanceled path returns the nested read error, and keep the zero-object and exact-check-count assertions. This changes the test checkpoint only; it does not weaken production behavior or alter the expected error precedence.

The correction was committed to `main` at `90cdb3267320c15e862137dcca3672a44287cb7e`. Runtime validation is pending a fresh user-provided root `debug*.log`; no local Go test or vet command was run in this session.


## 1087 — Release shared decoded-stream waiter leases when Context methods panic

The ObjectResolver panic-safety audit found that `acquireDecodedObjectStream` increments a shared call's consumer reference before invoking the waiter's `Context.Done()` and before checking `Context.Err()` at result delivery. A panic from either caller-supplied method previously bypassed the explicit release paths, leaving the reference count elevated and retaining the decoded payload plus local and parent budget reservations indefinitely.

Move the shared-call wait into a lease-owning helper. It creates an idempotent release closure immediately after the reference is acquired, transfers that closure only with a successful result, and releases it during panic unwinding while preserving the original panic even if an external release callback also panics. The canceled-producer retry path still drops its lease before waiting for the old call's final release.

Add deterministic regressions for a panicking `Done()` and a panicking second `Err()` on an already-completed shared decode. Both assert that the waiter panic propagates, the producer's sole reference remains valid, and final producer release clears the decoded-call map, aggregate budget, and parent reservation exactly once.

Focused validation:

```sh
go test ./internal/syntax -run '^TestAcquireDecodedObjectStreamWaiterPanicReleasesLease$' -count=1 -timeout=30s
```

Runtime validation is pending a fresh user-provided root `debug*.log`.


## 1088 — Transfer header-budget ownership only after successful admission

A panic-safety audit found a double-release path in `acquireObjectStreamHeader`. The builder stored the requested header reservation in its cleanup variable before calling `sourceReadBudget.acquire`. That budget helper already rolls back a newly granted reservation if the caller's post-grant `Context.Err()` panics. The builder's panic defer then attempted to release the same amount again, masking the original panic and potentially leaving `headerBuilding` uncleared so other waiters could block indefinitely.

Keep the requested amount separate and transfer it into the builder-owned reservation only after `acquire` returns successfully. Add a deterministic regression that panics on the budget helper's post-grant context checkpoint, verifies the original panic is preserved, confirms the header build marker and budget are cleared, and proves a subsequent live-context caller can successfully rebuild the header.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectStreamHeaderBudgetContextPanicDoesNotDoubleRelease$' -count=1 -timeout=30s
```

Runtime validation is pending a fresh user-provided root `debug*.log`.


## 1088 — Fix regression-test helper name collision

The user's root `debug.log` records compile-time redeclaration errors in `go vet ./...`, the focused header-budget regression, and the syntax package test. The new regression reused the existing package-level `panicAtErrResolverContext` helper name and redeclared its `Err` method. Rename only the newly appended helper and its test references to `headerBudgetPanicAtErrResolverContext`; preserve the existing helper and production implementation. The prior run did not execute the regression body because compilation failed. Re-run the focused regression, syntax package, and vet after this correction.


## 1093 — Validate header-budget panic ownership and cleanup

The fresh root `debug.log` was read in full after the helper-name correction was pulled. It records successful exit status for the focused `TestObjectStreamHeaderBudgetContextPanicDoesNotDoubleRelease`, the uncached `internal/syntax` package suite, and `go vet ./...`. The package suite completed in 14.758 seconds. The focused regression confirms that the original post-grant Context panic is preserved, the budget helper's rollback is not double-released by the header builder, the shared build marker is cleared, and a subsequent live-context build can reserve and retain the header budget.

This validates the header reservation ownership transfer fix and its regression test. It does not constitute a fresh full-repository `go test ./...` run; that broader validation remains separate.


## 1094 — Audit resolver Close against in-flight resolution and cache lease publication

A fresh root `debug.log` was enumerated and read in full at the current main head. It records successful exit status for the focused header-budget panic regression, the uncached `internal/syntax` suite (12.499 seconds), `go vet ./...`, and the uncached full repository suite across all seven packages. This is the first supplied log in this sequence that confirms a full `go test ./...` pass after the header-budget fix.

Audited `ObjectResolver.Close`, `resolveContextAttempt`, `cacheObjectLocked`, and `runCacheReservationReleases`, together with the deterministic Close/reservation/eviction regressions. The state transitions are consistent: Close marks the resolver closed and detaches the current cache under `r.mu`; external release callbacks run after unlocking; a resolution admitted before Close may finish for its callers but publication observes the closed state and leaves the result uncached; a reservation acquired while Close races publication is transferred to the detached release list and released exactly once. Existing regressions cover Close during ReaderAt, external reservation, cache publication, eviction, callback panic/re-entry, concurrent Close, and waiter completion.

No concrete production defect was established in this audit, so no speculative synchronization change was made. In particular, adding `admissionMu` to Close would unnecessarily couple shutdown to caller Context methods and external reservation admission; current lock ordering and publication checks already prevent post-Close cache insertion. Next review should examine cancellation/panic safety of cache-hit delivery and the lifetime/accounting contract for values returned while Close concurrently releases their cache lease.

Validation evidence is user-provided only; no local Go test or vet command was run in this session.


## 1095 — Validate cache-hit delivery and clarify cache-lease lifetime

The latest root `debug.log` was enumerated and read in full. It records successful exit status for the focused header-budget panic regression, the uncached `internal/syntax` suite (12.910 seconds), `go vet ./...`, and `go test ./... -timeout=300s`. The full-repository command reports all seven packages successful, with package results served from the Go test cache.

Reviewed cache-hit admission and delivery, in-flight waiter delivery, `Close`, and the parent cache-budget callback contract. A cache hit copies the `IndirectObject` value while holding the state mutex, then performs the caller's final `Context.Err()` check after unlocking. Thus a Context panic cannot strand the resolver mutex, and cancellation at delivery returns a zero object while leaving the valid cache entry intact. Concurrent Close may detach the cache and release its parent accounting lease after the value has been copied; the returned Go value remains valid because its slices/maps are still strongly referenced by the caller. The callback is a cache-residency accounting hook, not an object-lifetime or memory-freeing hook. No production defect was demonstrated in this path.

The audit also identified a design boundary for future review: `admissionMu` serializes the admission/publication checkpoint, and caller `Context.Err()` is invoked while that gate is held (but not while `r.mu` is held). Panic cleanup correctly releases the gate, but a custom Context implementation that synchronously re-enters the same resolver from `Err()` could deadlock on the non-reentrant gate. Existing Context implementations and tests do not exercise this reentrant behavior. Do not change the gate without preserving the tested ordering that ensures admitted waiters join an in-flight call before its producer publishes or panics. Treat this as an API/design contract question requiring a deterministic regression and careful synchronization redesign, not as a proven regression in standard contexts.

No Go source or tests were changed in this audit. The cache-lease lifetime distinction is recorded in the architecture documentation. Validation evidence is user-provided; no local Go command was run in this session.


### #1096 — Make ObjectResolver Context reentrancy limitation explicit

A targeted review of `resolveContextAttempt` confirmed that caller-provided `Context.Err()` runs while `admissionMu` is held, although `r.mu` is released. A custom Context whose `Err()` synchronously calls `Resolve` or `ResolveContext` on the same resolver therefore attempts to reacquire the non-reentrant admission gate and can deadlock. This is a real API usage constraint, not a standard-context cancellation failure. The gate also preserves a tested ordering property: callers that reach the serialized admission checkpoint before producer publication must be allowed to join the in-flight call. Removing the gate or moving the checkpoint outside it can change that behavior, so no synchronization rewrite was made without a design that preserves the waiter/publication ordering.

Document the restriction on `ResolveContext` and in the architecture guide: methods of a custom Context passed to one resolver operation must not synchronously re-enter that same resolver through `Resolve` or `ResolveContext`. Standard context cancellation remains unaffected. The existing test suite does not contain a reentrant Context regression; runtime validation of this documentation/API clarification is pending the next user-provided root `debug*.log`.


### #1097 — Scope the resolver reentrancy restriction to Context.Err

A second pass over `resolveContextAttempt` and the publication path found that the #1096 wording was broader than the implementation evidence: the admission gate surrounds calls to the custom Context's `Err` method, not calls to `Deadline`, `Done`, or `Value`. The public API comment and architecture guide now identify `Err` specifically, and explain that it is called at both serialized admission and publication checkpoints. This avoids incorrectly discouraging unrelated Context methods while retaining the actual same-resolver synchronous re-entry warning. No runtime code changed. The existing uncached syntax, full-repository, and vet results in the supplied log validate the preceding #1096 state; this wording refinement awaits the next supplied root `debug*.log` for post-commit confirmation.

## 1086 — Verify read-lease release callbacks can re-enter the resolver

The resolver releases its local source-read byte reservation and read slot before invoking the optional parent `ReserveReadBytes` release callback. This ordering is required because the callback may synchronously resolve another object using the same resolver and the same bounded read capacity. Existing tests cover re-entrant decoded-stream release callbacks and cache callbacks, but did not directly exercise the source-read lease path.

Added `TestObjectResolverReadLeaseReleaseCallbackCanReenterDifferentReference`. The first object's parent read-lease release callback resolves a second object while the resolver is configured with exactly one read slot and one read-window's worth of aggregate capacity. The regression verifies both objects resolve, both parent leases are released exactly once, and the local byte budget, waiter queue, and slot count return to zero.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverReadLeaseReleaseCallbackCanReenterDifferentReference$' -count=1 -timeout=60s
```

Then run the syntax package. Runtime validation is pending the next user-provided root `debug*.log` results; the prior log predates this regression.

## #1113 — Preserve late cancellation across compressed-object stage errors

`readCompressedObject` wrapped errors from three nested stages without a final caller-context check: decoded object-stream acquisition, object-stream header indexing, and compressed-member parsing. Each stage performs its own cancellation checks, but cancellation can become observable after its final check and before the outer resolver wraps the diagnostic. This is the same propagation-boundary class addressed for the nested object-stream container lookup in #1112.

Add a final `ctx.Err()` check before each of those three wrappers. Add `TestObjectResolverCompressedStageErrorsPreferLateCancellation`, with independent decode, header-index, and member-parse failure fixtures. Each case measures the uncanceled path and cancels exactly at the newly added outer propagation checkpoint, asserting `context.Canceled` and a zero object.

Focused validation:

```sh
go test ./internal/syntax -run '^TestObjectResolverCompressedStageErrorsPreferLateCancellation$' -count=1 -timeout=60s
```

Then run `go test ./internal/syntax -count=1 -timeout=120s` and `go vet ./...`. Runtime validation is pending the next user-provided root `debug*.log` results.


### #1113 regression fixture checkpoint correction

The initial supplied root `debug.log` showed that all three subtests reached their intended stage-specific structural errors, but the injected cancellation threshold was one check too high. The outer `readCompressedObject` propagation checkpoint is the final `Context.Err()` call on each uncanceled baseline path, so its exact threshold is `baselineCtx.checks`, not `baselineCtx.checks + 1`. The regression was corrected to cancel at the measured baseline count. The subsequent root `debug.log` records exit 0 for the focused regression, uncached `internal/syntax` suite, `go vet ./...`, and uncached full repository suite (`go test ./... -count=1 -timeout=300s`); all seven packages pass. The corrected #1113 implementation and regression are runtime-validated against `6d10e8c`; commit `cc180da` adds the successful test log.


## #1096–#1097 — Validate the ObjectResolver Context reentrancy contract

Enumerated the remote repository root and read every matching `debug*.log`; this run contains only `debug.log`. The log records a successful fast-forward pull from `cc180da9` to `563f7679`, followed by exit 0 for `go test ./internal/syntax -count=1 -timeout=120s`, `go vet ./...`, and `go test ./... -count=1 -timeout=300s`. The full suite reports all seven packages successful.

Re-read `ResolveContext`, `resolveContextAttempt`, the serialized publication path, and the architecture/API comments. The gate is held while custom `Context.Err` runs, but the resolver state mutex is not held during those callbacks. The public contract now scopes the same-resolver synchronous re-entry warning to `Err`, rather than incorrectly implying that `Deadline`, `Done`, or `Value` execute under the gate. This is a documented constraint for nonstandard Context implementations; ordinary standard-context cancellation is unaffected. The gate also protects the tested admission-before-publication ordering, so removing it without an alternative linearization protocol would be unsafe. No Go source or tests were changed in this audit, and no claim is made that a custom reentrant `Err` callback is supported.


## 2027-01-01 — Audit shared decoded object-stream state and lease lifecycle

Enumerated the repository root and read every matching `debug*.log`; this run contains only `debug.log`. The log records a successful fast-forward pull from `4fa2aaac` to `e1af7604`, followed by exit 0 for the uncached `internal/syntax` suite, `go vet ./...`, and the uncached seven-package `go test ./... -count=1 -timeout=300s`. The later `6e4d674a` commit updates the log only; its recorded test baseline is `e1af7604`, not the log commit itself.

Audited `acquireDecodedObjectStream`, `waitDecodedObjectStream`, `decodedObjectStreamRelease`, `releaseDecodedObjectStream`, `acquireObjectStreamHeader`, and `Close`, together with the decoded-stream and header-budget concurrency regressions. The shared-call reference count is updated under `r.mu`; canceled producers remove the old call before waking waiters, and retrying waiters wait for the old call's `released` signal so the external parent reservation is returned before a replacement producer reserves capacity. Each consumer retains a lease while parsing or building/using the shared header, so the final lease can clear the decoded payload and header index and return both local budgets before invoking the external release callback. The callback runs outside resolver locks, and existing tests exercise same-key reacquisition, callback panic, reentrant Close, concurrent lease release, producer/waiter cancellation, replacement-call races, and header-builder lifetime.

No concrete production defect was established in this pass. In particular, the current tests already cover the suspected final-release/same-key-reacquisition and producer-panic/waiter-wakeup boundaries; changing the state machine without a failing counterexample would be speculative. No Go source or test files were changed. Validation evidence is from the user's root log; no local Go test or vet command was run in this session. The next useful review target is the parent reservation callback contract for decoded-stream acquisition (as distinct from its release callback), including whether same-resolver re-entry is intentionally unsupported and should be documented consistently with the cache-reservation callback contract.


## 2027-01-01 — Define decoded-byte reservation callback reentrancy

The repository-root enumeration found one matching log, `debug.log`, and the complete file was read. It records a successful pull from `6e4d674a` to `4f7fab58`, then exit 0 for the uncached syntax package tests, `go vet ./...`, and the uncached seven-package full suite. The log commit `f1043327` changes only this log; the tested source/documentation baseline is `4f7fab58`.

Reviewed the exact `acquireDecodedObjectStream` ordering. The producer installs its call in `decodedObjectStreams`, acquires the resolver-local aggregate decoded-byte budget, and invokes `ReserveDecodedBytes` before decoding and publishing `call.done`. No resolver mutex is held while the parent callback runs, but absence of the mutex does not make synchronous same-resolver resolution safe: a same-key nested resolve joins the unpublished call and waits for the callback's own return; a different-key nested resolve may wait for aggregate capacity retained by the outer producer. If the callback waits synchronously for either nested operation, the outer producer cannot make progress.

The release callback is deliberately different. It is invoked after the final lease has detached the call and the resolver-local decoded-byte budget has been returned, outside the resolver mutex; the existing same-key reacquisition regression demonstrates that this callback may re-enter safely. Closing the resolver from the acquisition callback remains allowed for already-admitted work.

Clarified these boundaries in the exported `ResolverOptions` field comments and `docs/ARCHITECTURE.md`, and recorded the follow-up in `docs/DEVELOPMENT_PLAN.md`. No runtime behavior or tests changed. The current user's log validates the preceding `4f7fab58` baseline only; these documentation commits require the focused syntax tests and vet to be rerun after pull. No local Go test or vet command was executed in this session.

## 1115 — Define source-read reservation callback reentrancy

The `ReserveReadBytes` acquisition callback executes while the resolver owns a
read slot and local aggregate read-byte reservation. Synchronously resolving
through the same resolver from that callback can block on either resource held
by the outer operation, so the callback contract now explicitly prohibits
same-resolver `Resolve` and `ResolveContext` calls. The callback remains free
to inspect resolver state or call `Close`.

The returned release callback runs after local read capacity and the read slot
have been returned, outside the resolver mutex, and may re-enter resolver
methods. This matches the release-side ownership ordering used by the decoded
object-stream and cache reservation paths.

This is a documentation-only clarification. The latest supplied root
`debug.log` validates `270d7cfc`, while current `main` is at the log-only
commit `68aef912`; these documentation updates still require user-side
validation after pull.

## 1116 — Specify parent reservation callback rollback semantics

Audited the three parent-budget acquisition paths in `ObjectResolver`. When an
acquisition callback returns both a release function and an error, each path
returns the partial parent lease rather than dropping it. Their error outcomes
are deliberately different: read-window and decoded-object-stream acquisition
errors fail the operation, while a cache-budget acquisition error only skips
cache retention and still returns the parsed object.

Release callbacks execute after the corresponding resolver-owned resources
have been returned or detached. A read/decoded release panic propagates after
local capacity cleanup; decoded shared-call waiters are unblocked. Cache
release batches attempt every detached callback before propagating the first
panic. Existing regression tests exercise lease-plus-error rollback, panic
cleanup, retries, and multi-lease release.

This is a contract/documentation clarification only; runtime behavior and tests
were not changed. The supplied root `debug.log` validates `ea151549`; the
current log-only main commit is `3f57cc16`. These documentation changes require
the focused syntax suite and vet after pull.

## 2027-01-01 — Release page-content decoded leases on Context panic

Reviewed the interaction between document lifecycle locking, task-slot
admission, and page-content decoded-byte reservations. `Document.Close`
waits for operations that have entered the lifecycle read lock, while queued
task waiters do not hold that lock; existing regressions cover both sides of
that boundary. The documented restriction that cleanup callbacks must not
synchronously re-enter `Document.Close` is pre-existing and was not changed.

Found a concrete panic-cleanup gap in `DecodePageContentsContext`: after a
stream decoder returned its decoded-byte release function, the method called
the caller-provided `Context.Err` before appending the decoded bytes. If that
custom method panicked, the operation-level defers released the task slot and
document read lock, but the decoded-byte lease was not returned.

Scoped the per-stream lease around the post-decode context checkpoint and
aggregation. Added a regression that measures the normal Context.Err call
count, injects a panic at the final post-decode checkpoint, and checks that
decoded-byte usage and active task slots both return to zero. Runtime
validation remains pending the next user-provided root `debug*.log`; no local
Go test or vet command was executed in this session.


## 2027-01-01 — Release unfiltered content-decoder lease on Context panic

Follow-up review of `DecodeWithBudgetLeaseContext` found that the no-filter
fast path differed from the filtered path's deferred cleanup. It reserved the
final decoded buffer and then called the caller's `Context.Err` during
chunked copying, but a panic at that point bypassed the explicit cancellation
release and leaked the decoded-byte reservation.

Added a deferred release guard for the unfiltered branch and transfer the
lease only after copying completes successfully. Added a deterministic
regression that injects a panic at the first post-reservation copy checkpoint
and asserts the reservation returns to zero. The existing filtered path
already has a deferred `currentRelease` cleanup guard.

The latest supplied `debug.log` validates through `003de966`, including
the preceding page-content lease panic regression, the full seven-package
suite, and vet. This new content-decoder change is not covered by that log;
focused content tests, the root package tests, and vet remain pending a fresh
user-provided log. No local Go test or vet command was run in this session.


## 2027-01-01 — Release predictor-buffer leases on Context panic

A further ownership audit of `DecodeWithBudgetLeaseContext` found that the
filtered path's outer deferred cleanup protected the current filter-stage
buffer, but not the additional overlapping predictor buffer. The predictor
reservation was released on returned errors, yet a custom `Context.Err` panic
inside `applyPredictorContext` bypassed those explicit releases and left the
predictor budget charged.

Wrapped predictor processing in a local deferred lease guard. Ownership is
transferred to the filter-chain state only after prediction succeeds and the
result passes the output-budget check. Added a regression that arranges for
`Context.Err` to panic immediately after the predictor reservation and checks
that both reservations are returned.

The supplied root `debug.log` validates the preceding unfiltered-buffer fix
through `cca31653`; it does not validate this predictor cleanup change. The
focused regression, content package tests, and vet require a fresh user-side
run. No local Go test or vet command was executed in this session.


## 2027-01-01 — Guard RunLength and streaming decoder leases on panic

Continued the decoded-buffer ownership audit beyond predictor processing.
Both `decodeRunLengthWithBudgetContext` and
`readBoundedWithBudgetContext` acquired reservations and then invoked
caller-provided `Context.Err` while producing their output. Their cleanup was
written on returned-error paths, so a panic at a context checkpoint skipped
release and leaked the corresponding decoded-byte budget.

Added deferred cleanup guards to both helpers. The guards transfer ownership
only on successful return of the completed decoded buffer; the bounded reader
continues to clear its release slot during explicit cleanup, keeping the
existing cancellation/error paths safe. Added deterministic RunLength and
Flate regressions that panic immediately after reservation and assert that
usage returns to zero.

The supplied root `debug.log` validates the previous `cca31653` baseline, not
the predictor, RunLength, or streaming-reader changes made in this session.
Focused tests, the content package suite, and vet remain pending fresh
user-provided logs. No local Go test or vet command was executed.


A final cleanup-order check made the bounded-reader release slot detach before
calling the external release callback. If that callback itself panics during
an explicit error cleanup, the deferred guard must not invoke the same
callback again while unwinding. This preserves single-invocation ownership
while still ensuring the lease is detached before external code runs.


## 2027-01-01 — Preserve cancellation and decoded-buffer ownership across content Flate finalization

A finalization-boundary audit of `internal/content.DecodeWithBudgetLeaseContext`
found that the Flate branch closed its zlib reader and then propagated an
existing read error or close error without another caller-context checkpoint.
If cancellation became observable during finalization, a checksum/read
diagnostic could mask the cancellation. The outer final-return check did not
cover this case because the filter-stage error returned before reaching it.

Added a context check immediately after `reader.Close()`, with cancellation
taking precedence over read/close diagnostics. The Flate stage lease is now
kept under a local cleanup guard until close and the context checkpoint both
succeed. This also handles a panic from a custom `Context.Err` at that new
boundary: the decoded-stage lease is detached and released exactly once before
the panic propagates.

Added deterministic regressions that corrupt a zlib checksum and cancel at
the post-close checkpoint, and that inject a Context.Err panic at the same
boundary while asserting exactly-once lease release and zero remaining
decoded-byte usage.

The remote root `debug.log` currently contains successful results from an
older source baseline (`cca31653`), not the current `main` baseline or this
change. The new focused tests, `internal/content` suite, `go vet ./...`, and
full uncached suite remain unverified pending fresh user-provided logs. The
available local shell has Go 1.23.2 while the module requires Go 1.26, and
network name resolution prevents cloning the repository for a local checkout;
no test command is claimed as executed.


## 2027-01-01 — Release ASCII filter output leases when Context callbacks panic

A follow-up ownership audit found that the ASCIIHex and ASCII85 filter branches
reserved their output buffers before calling their context-aware decoders, but
did not scope those reservations with deferred cleanup. A panic from a custom
`Context.Err` during decoder capacity scanning or decoding therefore bypassed
the generic returned-error cleanup and leaked the stage lease.

Added `decodeReservedBufferContext` to share the reservation, decode, and
ownership-transfer sequence. It releases the reservation on ordinary decode
errors and panics, and transfers the lease only after successful decoding.
Both ASCII filter branches now use this helper.

Added table-driven ASCIIHex and ASCII85 regressions that arrange for the
reservation callback to arm a panic at the next context checkpoint, then
assert that the panic is preserved, the release callback runs exactly once,
and decoded-byte usage returns to zero.

Validation remains pending. The current root `debug.log` predates the
Flate-finalization and ASCII lease changes; focused decoder tests, the
`internal/content` package suite, vet, and the full uncached suite have not
been run in the current environment.


## 2027-01-01 — Correct Flate post-close cancellation test checkpoint

The supplied root `debug.log` contains one file and records a pull from
`81fb7562` to `451e559e`. The focused Flate finalization regression failed:
its injected context allowed exactly the measured baseline number of successful
checks, but that count already includes the post-close checkpoint itself. As a
result, the checksum error was returned before the test's context could report
cancellation. The ASCIIHex/ASCII85 panic regressions and Flate close-check panic
regression passed; `go vet ./...` passed; the full suite failed only in the
same Flate cancellation test.

Corrected the fixture to allow `baseline.calls - 1` successful checks, making
cancellation observable at the final post-close checkpoint. This is a test
fixture correction; the production cancellation precedence and lease guard are
unchanged. Runtime confirmation requires the next fresh root `debug*.log` run.


## 2027-01-01 — Detach final content-filter lease before cancellation cleanup

The final caller-context checkpoint in the filtered content decoder explicitly
called the current decoded-buffer release callback on cancellation, but left
the callback in the outer deferred cleanup slot. Returning then caused the
defer to invoke the same callback again. This could underflow a byte-budget
counter or duplicate any external release side effect.

Changed the cancellation branch to move the callback to a local variable and
clear `currentRelease` before invoking it. Added an ASCIIHex regression that
measures the successful baseline Context.Err count and injects cancellation
at the final checkpoint, asserting cancellation is returned, no decoded
result/lease escapes, usage returns to zero, and release runs exactly once.

The supplied root `debug.log` validates commit `a9fddecb` for the focused
Flate/ASCII regressions, the uncached `internal/content` suite, and
`go vet ./...`. It does not include this new final-lease regression or the
current `f0b18283` main tip. No local Go test is claimed for this change.


## 2027-01-01 — Observe cancellation while scanning LZW control codes

A cancellation audit of the LZW streaming path found a gap that the outer
bounded reader could not cover. Its context checkpoint runs before calling
Read, but lzwReader.nextPhrase can consume arbitrarily many clear-table codes
internally without producing output. A stream containing a large control-code
prefix could therefore keep the decoder busy without observing cancellation.

The LZW reader now receives the active context and checks it on each phrase
iteration, so repeated clear codes and other non-output control flow remain
interruptible. Added a deterministic regression with 20,000 clear codes and
a context that cancels after the first code is consumed.

No test or vet command was run in this session. The latest supplied root
debug.log validates the previous dfe1c6a8 baseline only; this LZW change
requires a fresh user-side focused test, package suite, and vet run.


## 2027-01-01 — Check cancellation while copying TIFF predictor buffers

A cancellation audit found that TIFF predictor decoding used a single
`append([]byte(nil), data...)` to copy the entire decoded stage before
checking the caller context. A large row could therefore spend the full copy
time without observing cancellation. In addition, a row with fewer than
16,384 samples has no periodic sample-loop checkpoint.

Changed the copy to bounded 16 KiB chunks with a context checkpoint before
each chunk. Added a deterministic 32 KiB, 16-bit single-row regression: its
sample loop never reaches the 16,384-sample checkpoint, so cancellation must
be detected by the chunk-copy loop itself.

No test or vet command was run in this session. The supplied debug.log
validates the previous LZW cancellation commit; this TIFF change requires a
fresh focused test, package suite, and vet run.


## 2027-01-01 — Roll back decoded-buffer reservations returned with errors

A filter-chain lease audit found that `reserveDecodedBuffer` treated a
reservation callback's error as proof that no lease had been acquired. The
callback can legally return both a release function and an error; discarding
that function leaked the partially acquired decoded-byte budget. The issue
affected every path using the shared reservation adapter, including ordinary
filter output and the overlapping predictor buffer.

The adapter now detaches and invokes a non-nil release callback before
propagating the reservation error. Added regressions for an ASCII filter-stage
partial acquisition and a Flate predictor-stage partial acquisition. Both
assert that the callback error is preserved, no final lease escapes, and all
accounted bytes return to zero.

The supplied root `debug.log` records a successful pull to `eb53cca8`,
followed by `go vet ./...`, the uncached `internal/content` suite, and
`go test ./... -timeout=300s`, all with exit 0. That test baseline includes
the TIFF predictor cancellation fix. It does not include this new partial
reservation rollback change; its focused regression, content package suite,
and vet remain pending a fresh user-provided log. No local Go test or vet
command was executed.


## 2027-01-01 — Validate TIFF predictor dimensions at the allocation boundary

A focused audit of TIFF predictor arithmetic found that the helper itself
performed unchecked multiplication and relied on its current caller to have
validated dimensions and bit depth. Although the present public decode path
validates these values first, the helper was not independently safe against
overflowing or invalid arguments. Added its own positivity, supported-bit-depth,
int64 multiplication, and platform-int checks before deriving the row size.

Also changed the bounded copy loop to derive each chunk length from the
remaining input, avoiding an overflowing `offset + chunkSize` intermediate
at the platform integer boundary. Added direct helper regressions for
overflowing dimensions, unsupported bit depth, and zero colors.

The supplied `debug.log` confirms the preceding partial-reservation rollback
commit `df5ea079` was pulled successfully. Its focused regression, uncached
content package suite, full `go test ./...`, and `go vet ./...` all exited 0.
Those results do not include this new TIFF helper hardening; fresh focused
testing, package testing, and vet remain pending. No local Go test or vet
command was executed.


## 2027-01-01 — Bound TIFF packed-sample bit offsets by platform int

The TIFF helper's existing platform check covered the rounded row byte count,
but the packed-sample helpers calculate bit offsets as `sample * bits` using
platform `int`. On 32-bit targets, the row byte count can fit in `int` while
the row bit count and sample count exceed its range. Converting that sample
count to `int` can wrap and skip the TIFF reconstruction loop.

Added a row-bit-count check against the platform-int maximum before deriving
row bytes or converting the sample count. Added a regression that runs on
32-bit targets and verifies the platform-limit error; it skips only the
32-bit-specific assertion on 64-bit targets.

The supplied root `debug.log` has one file and records `git pull` as
"Already up to date", followed by exit 0 for `go vet ./...`, the full
`go test ./... -timeout=300s` suite (cached), the uncached
`internal/content` package suite, and the TIFF dimension regression. Those
results validate the preceding `70617241` source baseline, not this new
32-bit arithmetic guard. Fresh focused tests, package tests, and vet remain
pending. No local Go test or vet command was executed.


## 2027-01-01 — Check cancellation during object-stream buffer growth copies

A cancellation audit of the bounded object-stream reader found that buffer
growth checked the context before and after copying the existing decoded
payload, but used one monolithic `copy`. With a large object-stream budget,
cancellation could remain unobserved for the duration of that copy.

Changed growth to copy in bounded 16 KiB chunks with a context checkpoint
before each chunk. Added deterministic regressions that cancel at the second
chunk checkpoint (after the first chunk has been copied) and at the post-copy
checkpoint, ensuring both prompt cancellation during copying and preservation
of the finalization check.

No test or vet command was run in this session. Fresh focused object-stream
tests, the uncached syntax package suite, and vet remain pending a user-provided
root `debug*.log` run.


Fixture calibration follow-up for #1129: the bounded reader performs context
checks after each read as well as before growth. Accounted for those existing
checks when selecting the deterministic cancellation points: check 9 now
cancels at the second 16 KiB copy-chunk checkpoint, after the first chunk has
been copied; check 10 cancels at the post-copy checkpoint. No production
behavior changed in this correction.


## 2027-01-01 — Validate the absolute object-stream member ceiling

The repository-root `debug.log` was read from the latest `main` snapshot. Its `git pull` completed successfully and advanced the user's checkout from `48f9f1b2` to `8a89d83d`, which contains the member-ceiling implementation and regression. The focused `TestObjectStreamMemberCountHasAbsoluteCeiling` test passed uncached (2.767s), the uncached `internal/syntax` package suite passed (12.271s), and `go vet ./...` exited 0. The root directory listing contains exactly one matching log, `debug.log`; no additional `debug*.log` shards were present.

This validates #1130 on the pulled `8a89d83d` source. It does not validate the earlier #1129 cancellation-copy change, because this log did not run its targeted cancellation regressions. The local session did not execute Go tests or vet; the results above are from the user's recorded Bash run.


## 2027-01-01 — Validate object-stream growth-copy cancellation

The latest root `debug.log` records a successful pull of the preceding documentation commits, then `go vet ./...`, the uncached `internal/syntax` suite (12.240s), and the focused `ObjectStream.*(Cancel|Cancellation)` suite (1.693s), all with exit code 0. The focused suite includes `TestReadObjectStreamBoundedChecksCancellationDuringGrowthCopy` and `TestReadObjectStreamBoundedChecksCancellationAfterGrowthCopy`, validating cancellation during the chunked growth copy and at its post-copy checkpoint. The root listing contains only `debug.log`; no additional matching shards were present. These are user-recorded test results; no local Go test or vet command was run in this session.


## 2027-01-01 — Bound object-stream header integer token allocations

The header parser inherited the general lexer token limit even though its numeric fields must fit unsigned 32-bit values. The lexer converts numeric token bytes to a string before parsing; a hostile header integer with a large run of leading zeroes could therefore allocate a large transient string that was not represented by the retained header-index reservation. Added a dedicated 32-byte token ceiling for object-stream headers, respecting stricter caller settings, and a regression that raises the general token limit to 1 MiB but verifies that the header-specific ceiling still rejects an overlong integer.

The supplied root debug.log validates the previous baseline only: the object-stream cancellation tests, uncached syntax suite, and vet passed before this change. The focused new regression, syntax package suite, and vet require a fresh user-provided run. No local Go test or vet command was executed.


## 2027-01-01 — Refine object-stream header token ceiling

The user-provided root debug.log showed that the initial 32-byte header-token ceiling rejected an existing long fractional spelling before the exact-integer validation could detect its non-zero fractional value that underflows when converted to float64. The focused oversized-token regression passed, the full internal/syntax suite failed on that pre-existing exact-integer regression, and go vet ./... passed. Increased the dedicated ceiling to 128 bytes, retaining a bounded transient conversion size while allowing the precision regression to reach exact-integer validation. The oversized-token test now exceeds the new ceiling and retains the 1 MiB general lexer setting. The correction awaits fresh user-run validation; no local Go test or vet was executed.


## 2027-01-01 — Include fixed header-build allocations in aggregate object-stream budget

A resource-accounting audit found that the aggregate header budget reserved only 32 bytes per declared member. That allowance covered a conservative per-member share of the two retained uint32 indexes and duplicate-detection map entries, but omitted fixed allocations: the Go map's initial bucket/header and the lexer/token scratch used while validating each header pair. For small /ObjStm values, the omitted fixed cost could exceed the entire reservation, allowing concurrent builders to exceed the configured aggregate header-memory ceiling even though every reservation succeeded.

Added a 1 KiB fixed per-header-build allowance to the existing 32-byte per-member reservation. The lease remains attached to the shared decoded-stream call until its final consumer releases it, so the scratch allowance is conservative for the full lifetime of the retained index. Updated aggregate-budget, cancellation-waiter, close, parse-failure, and below-budget regressions to assert the complete reservation size. The per-resolver default remains 64 MiB; callers configuring very small header budgets must now account for the fixed build overhead.

The preceding user-provided `debug.log` confirms the 128-byte token-limit correction: focused exact-integer/token-bound tests, the uncached `internal/syntax` suite (11.769s), and `go vet ./...` all exited 0. This new accounting change has not yet been run by the user; focused header-budget tests, the syntax suite, and vet are pending. No local Go test or vet command was executed.


## 2027-01-01 — Correct test fixtures after header-budget accounting change

The latest root `debug.log` contains exactly one matching file and no `debug*.log` shards. The user's checkout pulled commit `07178d1c`. The six-test focused header-budget command passed and `go vet ./...` exited 0, but the uncached `internal/syntax` suite failed: many pre-existing resolver lifecycle tests configured aggregate header budgets of 32 or 64 bytes, below the new 1 KiB fixed reservation plus per-member allowance. Those tests consequently failed during budget admission rather than exercising cancellation, waiter handoff, parse-error caching, Close, and panic cleanup. One cancellation-check-count assertion also differed because its test never reached the intended parse/publication path.

Updated 29 one-member 32-byte fixtures and three one-member 64-byte fixtures in `resolver_test.go` to use `objectStreamHeaderReservationSize(1)`, and retained the two-member cancellation fixture at `objectStreamHeaderReservationSize(2)`. Updated the two 64-byte panic-mutex fixtures similarly. These are test-fixture corrections only; no production behavior was changed in this follow-up. The complete syntax suite, relevant resolver lifecycle regressions, and vet must be rerun from the new commits. No local Go test or vet command was executed.


## 2027-01-01 — Correct remaining object-stream header reservation assertions

The latest root listing contains exactly one matching log, `debug.log`, and no numbered shards. It records a successful pull of the fixture-budget update, followed by a successful `go vet ./...`. Both the focused header-lifecycle command and the uncached `internal/syntax` suite failed. The failures show that the previous fixture pass changed resolver limits to the new 1,056-byte per-member reservation but left several expected retained-budget values and temporary-budget handoff assertions at 32 bytes. The cleanup/replacement regression also intentionally keeps an old cached header alive while building a replacement for the same object key; its configured aggregate budget was still only one header reservation, so the replacement blocked until the test timed out.

Updated the retained-reservation assertions and diagnostics to use `objectStreamHeaderReservationSize(1)`, while preserving 32-byte temporary blockers where those tests deliberately occupy part of the budget to force a waiter. Increased only the same-key replacement test's aggregate header budget to two reservations and updated its concurrent-usage expectation. No production code changed. The latest source and test changes are committed directly to `main`; focused header-lifecycle tests, the uncached syntax package suite, and `go vet ./...` require a fresh user run. No local Go test or vet command was executed.


## 2027-01-01 — Fix header reservation test compilation

The latest root listing again contains only `debug.log`, with no numbered shards. The user's checkout pulled the previous assertion fixes. The log shows that `go vet ./...`, the focused header-lifecycle tests, and the full `internal/syntax` suite all failed at compile time on the same test declaration: `const headerReservation = objectStreamHeaderReservationSize(1)`. A function call is not a Go constant expression. Changed the declaration to a local variable assignment; no production code changed. The focused tests, uncached syntax suite, and vet need to be rerun from this commit. No local Go test or vet command was executed.


## 2027-01-01 — Validate resolver panic-safety and source-object publication cancellation

- Reviewed every root `debug*.log` match on `main`; only `debug.log` exists (no numbered fragments in this run).
- The log shows `git pull` fast-forwarded `main` to `8b0a1f4`, then the focused object-stream-header panic/lifecycle tests passed (2.969s), the uncached full `internal/syntax` package passed (11.842s), and `go vet ./...` exited 0.
- This validates the #1085 admission/cache-hit/final-publication Context panic protections and, because its deterministic regression is part of the syntax package, #1043's final source-resolved-object publication cancellation check.
- No full-repository `go test ./...` command appears in this log; validation is limited to the recorded focused test, syntax package, and vet runs. No local test execution is claimed.
- Next: continue auditing bounded object-stream header accounting and resolver cancellation/panic cleanup at ownership-transfer boundaries; add a narrowly targeted regression before changing production behavior.



### #1112 validation update

The latest root `debug.log` was enumerated and read in full; it is the only root-level `debug*.log` match. After pulling through `62e912e`, the user ran the uncached `internal/syntax` suite, `go vet ./...`, and `go test ./... -timeout=300s`; all three commands exited 0. The full suite reports all seven packages successful, with some packages served from the Go test cache. The current `main` head `b5f297f` differs from the tested code state only by the subsequent `debug.log` update, so this evidence validates #1112 and the current code. This supersedes the earlier pending-validation note above.



## 2027-01-01 — Check cancellation before predictor output allocation

A focused content-decoder audit found that both PNG and TIFF predictor paths
allocated their full output buffer before the first context check in the row
or copy loop. The decoded filter stage may already be large, and predictor
decoding holds a second full-size buffer concurrently; cancellation becoming
observable after filter decoding or predictor-budget admission therefore did
not prevent this additional allocation.

Added a context checkpoint immediately before the PNG and TIFF output-buffer
allocations. Added a deterministic regression for both predictor types using a
pre-canceled context and `testing.AllocsPerRun`, asserting that the call
returns no output and performs zero allocations.

The latest root `debug.log` records a successful pull through `6c97f94`,
then `go test ./... -timeout=300s` and `go vet ./...`, both with exit 0.
The full-suite output reports `internal/content` as `ok` (8.611s, not cached),
so it executed and passed the new `TestPredictorsObserveCancellationBeforeOutputAllocation`
regression for both PNG and TIFF predictors. The log did not run the separate
focused `-run` command, but the uncached package run provides direct coverage.
These are user-recorded results; no local Go test or vet command was run.



## 2027-01-01 — Check cancellation before content-operation growth allocation

A cancellation audit of the content parser found that operation-slice growth
checked the context before deciding to grow, then allocated and copied a
replacement backing array before its next context check. The parser permits
up to 1,048,576 operation records, so cancellation becoming observable in
that interval could still cause a large transient allocation.

Added a context checkpoint immediately before the replacement allocation,
while retaining the post-copy checkpoint. Added an allocation-count regression
that cancels at the pre-allocation checkpoint and asserts zero allocations;
the existing post-copy cancellation regression now targets the later check
explicitly.

Fresh user validation is pending for the focused operation-growth tests, the
uncached content package suite, and `go vet ./...`. No local Go test or vet
command was run.
