### 550. Normalize and consistently bound XRef file fuzz harnesses

- Apply canonical gofmt formatting to the standalone startxref and revision-chain fuzz targets.
- Reuse the end-to-end XRef fuzz options for ParseXRefChain so parser depth, object count, array/dictionary sizes, token bytes, section bytes, revision count, and aggregate entry count remain explicitly bounded.
- Keep the 1 MiB fuzz-input ceiling on both standalone targets.
- Status: formatting and shared resource-budget configuration committed directly to main; focused fuzz seed tests and fuzz smoke runs pending the next user-provided debug.log.

