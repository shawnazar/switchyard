#!/bin/sh
# Runs switchyard on kind with the fake CLI: no subscription, no sandbox runtime.
# The same setup backs the Chainsaw e2e test (test/e2e/quickstart).
#
#   hack/quickstart.sh up     create the cluster, registry, store and install the chart
#   hack/quickstart.sh down   delete them
#
# CONTAINER_TOOL=podman works too (with KIND_EXPERIMENTAL_PROVIDER=podman).
set -eu
cd "$(dirname "$0")/.."

CT=${CONTAINER_TOOL:-docker}
CLUSTER=${CLUSTER:-switchyard-quickstart}
REG=switchyard-registry
REG_PORT=5001
OUT=_quickstart
NODE_IMAGE=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
REGISTRY_IMAGE=docker.io/library/registry:3@sha256:478f5cb50b0be69cec368703677c25cfc92f69b47dc35ad0d79f797f461f00d2
SEAWEEDFS_IMAGE=docker.io/chrislusf/seaweedfs@sha256:ac75168c58bd25cb9a01ae7e41647373c53a20894ed5696f3aa2d17f12a29e6f
KUBECTL="kubectl --context kind-$CLUSTER"

say() { printf '==> %s\n' "$*"; }

down() {
  kind delete cluster --name "$CLUSTER" || true
  "$CT" rm -f "$REG" >/dev/null 2>&1 || true
  rm -rf "$OUT"
}

push_flags() { [ "$CT" = podman ] && echo "--tls-verify=false" || true; }

digest() { # repository -> sha256:... of its dev tag in the local registry
  curl -fsSI \
    -H 'Accept: application/vnd.oci.image.index.v1+json' \
    -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
    -H 'Accept: application/vnd.docker.distribution.manifest.list.v2+json' \
    -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' \
    "http://localhost:$REG_PORT/v2/$1/manifests/dev" | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}'
}

up() {
  mkdir -p "$OUT"
  if [ "$("$CT" inspect -f '{{.State.Running}}' "$REG" 2>/dev/null || true)" != true ]; then
    say "starting the local registry on localhost:$REG_PORT"
    "$CT" run -d --restart=always -p "127.0.0.1:$REG_PORT:5000" --name "$REG" "$REGISTRY_IMAGE" >/dev/null
  fi
  if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
    say "creating kind cluster $CLUSTER"
    kind create cluster --name "$CLUSTER" --image "$NODE_IMAGE" --wait 2m
  fi
  # Nodes resolve localhost:5001 to the registry container (kind's local registry pattern).
  for node in $(kind get nodes --name "$CLUSTER"); do
    "$CT" exec "$node" mkdir -p "/etc/containerd/certs.d/localhost:$REG_PORT"
    printf '[host."http://%s:5000"]\n' "$REG" | "$CT" exec -i "$node" cp /dev/stdin "/etc/containerd/certs.d/localhost:$REG_PORT/hosts.toml"
  done
  "$CT" network connect kind "$REG" 2>/dev/null || true

  say "building and pushing images"
  for t in manager clone uploader fakecli; do
    "$CT" build -q --target "$t" -t "localhost:$REG_PORT/switchyard-$t:dev" . >/dev/null
    # shellcheck disable=SC2046
    "$CT" push -q $(push_flags) "localhost:$REG_PORT/switchyard-$t:dev" >/dev/null
  done
  manager=$(digest switchyard-manager)
  clone=$(digest switchyard-clone)
  uploader=$(digest switchyard-uploader)
  fakecli=$(digest switchyard-fakecli)
  for d in "$manager" "$clone" "$uploader" "$fakecli"; do
    case "$d" in sha256:*) ;; *) echo "could not read an image digest from the registry" >&2; exit 1 ;; esac
  done

  say "installing the chart (sandbox.required=false: kind has no sandbox runtime)"
  helm --kube-context "kind-$CLUSTER" upgrade --install switchyard charts/switchyard \
    --namespace switchyard-system --create-namespace --wait --timeout 3m \
    --set image.repository="localhost:$REG_PORT/switchyard-manager" --set image.digest="$manager" \
    --set jobImages.clone.repository="localhost:$REG_PORT/switchyard-clone" --set jobImages.clone.digest="$clone" \
    --set jobImages.uploader.repository="localhost:$REG_PORT/switchyard-uploader" --set jobImages.uploader.digest="$uploader" \
    --set sandbox.required=false --set sandbox.runtimeClassName= >/dev/null

  say "starting the S3-compatible store"
  sed "s|SEAWEEDFS_IMAGE|$SEAWEEDFS_IMAGE|" hack/quickstart/s3.yaml | $KUBECTL apply -f - >/dev/null
  $KUBECTL apply -f hack/quickstart/tenant.yaml >/dev/null
  if ! $KUBECTL -n team-a get secret s3-creds >/dev/null 2>&1; then
    # Throwaway credentials, generated here and kept only in two in-cluster Secrets.
    access="qs$(openssl rand -hex 8)"
    secret="$(openssl rand -hex 20)"
    cfg=$(mktemp)
    chmod 600 "$cfg"
    printf '{"identities":[{"name":"quickstart","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Admin","Read","Write","List"]}]}' \
      "$access" "$secret" >"$cfg"
    $KUBECTL -n switchyard-demo create secret generic seaweedfs-s3 --from-file=s3.json="$cfg" >/dev/null
    rm -f "$cfg"
    $KUBECTL -n team-a create secret generic s3-creds \
      --from-literal=access-key-id="$access" --from-literal=secret-access-key="$secret" >/dev/null
    unset access secret
  fi
  $KUBECTL -n switchyard-demo rollout status deploy/seaweedfs --timeout 3m >/dev/null
  for _ in $(seq 1 30); do
    $KUBECTL -n switchyard-demo exec deploy/seaweedfs -- sh -c 'echo "s3.bucket.create -name runs" | weed shell' 2>/dev/null |
      grep -Eq 'created bucket|already exists' && break
    sleep 2
  done

  for mode in succeed quota; do
    name=todos-$mode
    sed -e "s|TASK_NAME|$name|" -e "s|FAKECLI_IMAGE|localhost:$REG_PORT/switchyard-fakecli@$fakecli|" \
      -e "s|FAKECLI_MODE_LINE|fakecli-mode: $mode|" hack/quickstart/task.yaml.tmpl >"$OUT/task-$mode.yaml"
  done
  say "ready. Tasks to try: $OUT/task-succeed.yaml and $OUT/task-quota.yaml (see docs/quickstart.md)"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
