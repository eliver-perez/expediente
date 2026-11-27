FROM ubuntu:24.04

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential bison flex libreadline-dev patchelf python3 zlib1g-dev \
    && rm -rf /var/lib/apt/lists/*
