FROM docker:24-cli

# Install common tools required by the setup script
RUN apk add --no-cache bash git openssh-client curl make ca-certificates

WORKDIR /work

# Copy repository into the image so the container can run the included setup script
COPY . /work

# Ensure the interactive setup script is executable
RUN chmod +x /work/build/scripts/setup.sh

# Default entrypoint runs the repository setup script; pass flags like --auto-yes
ENTRYPOINT ["/bin/bash", "/work/build/scripts/setup.sh"]
