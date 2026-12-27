# Security policy

## Supported versions

Only the latest release gets security fixes.

## Reporting a problem

Please do not open a public issue. Report it privately through
[GitHub's private vulnerability reporting](https://github.com/visparashar/bugdecoy/security/advisories/new).
You should get a first answer within a week. Once a fix is released, the
advisory is published with credit to you, unless you prefer otherwise.

## What bugdecoy does with your code

bugdecoy runs your project's own build and tests through the mutation
engine for your language (PIT, Gremlins, mutmut, StrykerJS or
cargo-mutants), so it runs whatever code your project contains, with your
permissions. Run it only on code you would build and test yourself.

It sends nothing anywhere. The engines may download their own plugins (for
example Maven fetches pitest-junit5-plugin) from the repositories your
build already uses. Reports are written to `.bugdecoy/` in the project.
