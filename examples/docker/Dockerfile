# Test-runner image for the striatum examples.
# checkov:skip=CKV_DOCKER_2: One-shot test-runner image; the process runs to completion and exits, so a HEALTHCHECK would never fire

# uv 0.13.8 (digest-pinned; Dependabot's docker ecosystem keeps it current)
FROM ghcr.io/astral-sh/uv@sha256:9e1afff0fa28872489c48436636abdb8b81f1a7cb4ad2052e73cb28b834f0027 AS uv

# golang 1.27, matching the version declared in go.mod
FROM golang@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb

COPY --from=uv /uv /uvx /usr/local/bin/

WORKDIR /opt/striatum-examples

# uv.lock is the single source of truth for Python versions; Dependabot's
# uv ecosystem keeps it up to date. Sync is frozen so the image always
# matches the committed lock exactly.
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen

# Put the synced venv (mlflow and friends) on PATH for the test run.
ENV PATH="/opt/striatum-examples/.venv/bin:$PATH"

# Run as a non-root user: the tests write only to temp dirs and an isolated
# HOME, so they never need elevated privileges, and a non-root default keeps
# mounted volumes (repo checkout, and especially the Docker socket, if you
# pass one so the tests can start their registry) safer.
RUN useradd --create-home --uid 10001 tester
# Use the numeric UID so the host system can resolve file ownership without
# the container's passwd database.
USER 10001
ENV HOME=/home/tester
