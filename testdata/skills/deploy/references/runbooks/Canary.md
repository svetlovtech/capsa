# Canary

One host at a time, and never the lighthouse itself.

| role | hosts | wait for |
| --- | --- | --- |
| canary | `harbor-canary-1` | the lighthouse reports it healthy |
| edge | the two edge hosts | ten minutes without a 5xx |
| fleet | everything else | the edge stayed green |
