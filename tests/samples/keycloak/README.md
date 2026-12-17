# Keycloak

Use `keycloakx` **7.4.0** from [codecentric](https://codecentric.github.io/helm-charts/) with [values.yaml](values.yaml). [This chart](https://github.com/codecentric/helm-charts/releases/tag/keycloakx-7.4.0) runs the official Keycloak image directly. It avoids a dependency on archived Bitnami builds. We override its 26.8.1 tag with the [stable 26.8.3 release](https://github.com/keycloak/keycloak/releases/tag/26.8.3).

| Image and tag source | Version | Checked |
| --- | --- | --- |
| [quay.io/keycloak/keycloak](https://quay.io/api/v1/repository/keycloak/keycloak/tag/?specificTag=26.8.3) | `26.8.3` | 2026-12-16 |

The fixture uses `start-dev` with an embedded database, the root HTTP path and a temporary bootstrap administrator. Run `make test-e2e-samples SAMPLES=keycloak` after [setup](../). Both deployments must return `UP` from `/health/ready` on port 9000.

On port 8080 the test checks `admin-cli` access and signs in separately through the `security-admin-console` login form. It verifies the callback URL and state, exchanges the authorization code using S256 PKCE and loads `/admin/master/console/` with the session cookies. Both clients must independently read the master realm from `/admin/realms/master` with HTTP 200.
