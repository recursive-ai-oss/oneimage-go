# Conformance

The library is judged by an internal conformance suite, a language-neutral set of
test cases with pixel tolerances, run against adapters for each implementation. oneimage-go passes every case the
C# library (RecursiveAI.OneImage 1.11.2) passes. A *recorded deviation* is a case where oneimage-go differs from the
suite's expectation and the suite records why (a bug, or behaviour the library documents). The counts are those of
oneimage-go at commit 9bb9cc4.

| Suite | Cases | Passes | Recorded deviations |
|---|---:|---:|---:|
| core | 363 | 362 | 1 |
| decode | 1015 | 1014 | 1 |
| drawing | 268 | 268 | 0 |
| encode | 337 | 337 | 0 |
| icc | 420 | 420 | 0 |
| layers | 164 | 164 | 0 |
| metafile | 464 | 464 | 0 |
| ops | 605 | 605 | 0 |
| pdf | 557 | 556 | 1 |
| psd | 324 | 324 | 0 |
| safety | 398 | 398 | 0 |
| svg | 1857 | 1729 | 128 |
| text | 470 | 470 | 0 |
| web | 140 | 140 | 0 |
| **Total** | **7382** | **7251** | **131** |
