# hello-lite

Sample declarative skill package for the `lite-skill` dry-run adapter.

```sh
lite-skill check . --action preflight
lite-skill route --scope execute
lite-skill check . --action complete
```

The adapter validates files and records hash-only checkpoints. It never executes this example; route real work through Offload.
