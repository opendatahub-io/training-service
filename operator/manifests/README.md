# Operand manifests

Kustomize manifests for the Training API operand rendered and applied by
the operator into `spec.appNamespace`:

- `base/`: ServiceAccount, auth-delegator binding for TokenReview, Service,
  and the Deployment (training-service REST API plus the oauth-proxy sidecar
  that fronts it). The Service carries the serving-cert annotation so the
  service CA auto-issues the proxy's TLS secret.
- `overlays/route/`: adds the OpenShift Route for `spec.exposure: Route`
  (TLS passthrough to the oauth-proxy). With `spec.exposure: Cluster` only
  the base is applied and the API is reachable in-cluster only.

Container images are replaced at apply time from the RELATED_IMAGE_
TRAINING_SERVICE and RELATED_IMAGE_OAUTH_PROXY environment variables.
