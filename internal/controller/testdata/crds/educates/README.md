# Educates' CRDs, for envtest

The operator admits a cluster claim only from a live WorkshopSession of a
WorkshopEnvironment, so the reconcilers read those two kinds. envtest runs
no Educates, so it serves their CRDs from here, and a test creates the
WorkshopEnvironment and WorkshopSession that Educates would.

Only the two kinds the operator reads are kept: `workshopenvironment.yaml`
and `workshopsession.yaml`.

## Provenance

Educates 4, from
`educates/educates-training-platform@1db98c3a1bcf30600dbaab5a598db3669444ec59`,
`installer/charts/educates-training-platform/charts/session-manager/crds/`,
copied unmodified below a two-line header naming their source. That is the
commit the `cluster-pool` test cluster runs Educates from.

## Refreshing

```sh
make vendor-educates-crds EDUCATES_REF=<commit>
```

Then change `EDUCATES_REF`'s default in the Makefile and the commit above
to the one pulled. Refresh them when the Educates the operator is tested
against moves, and not otherwise: a schema newer than the one installed
beside the operator would let a test pass against a field Educates does
not have.
