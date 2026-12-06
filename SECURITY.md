# Security

Report a vulnerability privately through [GitHub's form](https://github.com/alpertarhan/agent-mesh/security/advisories/new), not in a public issue. Say which agm version and harness you used and how to reproduce it. Fixes ship in a new release; older versions are not patched.

By design, any process of the same user that can reach the socket can act as any agent (see the [trust model](README.md#trust-model)); that alone is not a vulnerability. A way past the socket's permissions, a pre-approval that lets a command other than agm run, or an `agm install` that damages a user's configuration is.
