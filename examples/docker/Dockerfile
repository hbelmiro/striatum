# Test-runner image for the striatum examples.
# checkov:skip=CKV_DOCKER_2: One-shot test-runner image; the process runs to completion and exits, so a HEALTHCHECK would never fire

# uv 0.13.8 (digest-pinned; Dependabot's docker ecosystem keeps it current)
FROM ghcr.io/astral-sh/uv@sha256:b22461f453ec935bce4a4c3f81f6a0b108868936a28d19ba268187a561bb27af AS uv

# golang 1.27, matching the version declared in go.mod
FROM golang@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5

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
