# OpenBastion Codespaces Docker storage

This Dev Container uses the Universal image and the official Docker-in-Docker feature. After each container start, `postStartCommand` runs `use-ephemeral-dind-storage.sh` as root.

The script redirects Docker and containerd runtime data to `/tmp/codespaces-dind/`, which is backed by the larger temporary Codespaces disk. **All Docker images, containers, volumes, build cache, and containerd metadata created in a session are disposable and are lost when the Codespace stops.** The feature's original named volumes are left untouched; no data is copied into or deleted from them.

The canonical portable script lives in the private repository [`eldorplus/codespace-maintenance-scripts`](https://github.com/eldorplus/codespace-maintenance-scripts), in `scripts/use-ephemeral-dind-storage.sh`. Keep this checked-in copy synchronized with that source. The current source revision is `a36f6ed`.

To inspect the target without changing daemon state:

```bash
bash .devcontainer/use-ephemeral-dind-storage.sh --check
```
