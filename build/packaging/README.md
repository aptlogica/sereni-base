# Setup-runner packaging

This folder provides a lightweight container image that runs the existing repository `build/scripts/setup.sh` inside a container while using the host Docker daemon. It enables a "one-command" setup on systems with Docker installed.

How it works
- Build the `serenibase/setup-runner` image (the image includes the Docker CLI and tools like `bash`, `git`).
- Run the image with the current repository mounted to `/work` and the host Docker socket mounted so the container can control Docker on the host.

Usage (Linux / macOS)

```bash
# from repo root
scripts/run-setup-docker.sh --auto-yes
```

This will:
- build the `serenibase/setup-runner` image
- run `/work/build/scripts/setup.sh --auto-yes` inside the container

Windows (Docker Desktop - named pipe)

Windows exposes the Docker Engine via a named pipe (`//./pipe/docker_engine`). Mapping this pipe into a container varies by CLI and shell. A sample `docker run` command for PowerShell (run as Administrator) is:

```powershell
docker run --rm -it \
  -v ${PWD}:/work \
  -v //./pipe/docker_engine://./pipe/docker_engine \
  -w /work \
  serenibase/setup-runner:latest --auto-yes
```

If the named-pipe mapping fails, you can run `build/scripts/setup.ps1` directly on Windows.

Notes
- The container uses the host Docker daemon; no privileged host changes are made.
- The container copies the repository at build-time; rebuild the image if you modify scripts used by the installer.
