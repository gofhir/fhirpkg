# Changelog

## [0.3.0](https://github.com/gofhir/fhirpkg/compare/v0.2.0...v0.3.0) (2026-12-07)


### Features

* merge candidates that differ only in generated narrative, and expose the root cardinality ([70a72c3](https://github.com/gofhir/fhirpkg/commit/70a72c37b8416d9979e0ffe3ccd69e1185602d2a))
* merge candidates that differ only in generated narrative, and expose the root cardinality ([38cb77e](https://github.com/gofhir/fhirpkg/commit/38cb77e0b9ae4c1850b12dc09a14edc10ee5339f))

## [0.2.0](https://github.com/gofhir/fhirpkg/compare/v0.1.0...v0.2.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* NewContext takes variadic options, conflicts are keyed by concrete type and the precedence order changed (an experimental parameter no longer wins over a stable inherited one; with no selection, a level tie goes to the core parameter).

### Features

* unify search parameter precedence and add selections and bindings ([f2fffd8](https://github.com/gofhir/fhirpkg/commit/f2fffd848fcd72c7e05ac9583b41f4f8f0ff60cc))

## 0.1.0 (2026-11-06)


### Bug Fixes

* **mutations:** make the verdicts deterministic under load ([3649644](https://github.com/gofhir/fhirpkg/commit/3649644cf1988369df8bdba8a4694bd38dc5ddde))
* **tgz:** bound the data after the tar archive ([066b09c](https://github.com/gofhir/fhirpkg/commit/066b09cb5b0d2a2f918ea72aa6bfb3b22a27cc3b))


### Performance Improvements

* **parity:** cut the CI cost of the parity checks ([010c84a](https://github.com/gofhir/fhirpkg/commit/010c84a2da0764e0b0205aed6d56217c0fb63034))
* **parity:** run the three long independent parity tests in parallel ([d91a23a](https://github.com/gofhir/fhirpkg/commit/d91a23ac0d3716060ef4dc896d9cc8e50730b642))
* **parity:** skip the informative normalizer benchmark in check-packages ([80fd6da](https://github.com/gofhir/fhirpkg/commit/80fd6daceffd39da6ff11d754235a3442bfb18f1))
* **parity:** spread the projection comparison over a pool of oracle processes ([7338c21](https://github.com/gofhir/fhirpkg/commit/7338c211802755c3ac6711332ae935234d77d9c3))
