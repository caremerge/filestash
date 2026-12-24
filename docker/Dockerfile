# STEP1: CLONE THE CODE
FROM alpine:latest as builder_prepare
WORKDIR /home/
RUN apk add git && \
    git clone --depth 1 https://github.com/caremerge/filestash

# STEP2: BUILD THE FRONTEND
FROM node:18-alpine AS builder_frontend
WORKDIR /home/
COPY --from=builder_prepare /home/filestash/ ./
RUN apk add make git gzip brotli && \
    npm install --legacy-peer-deps && \
    make build_frontend && \
    cd public && make compress

# STEP3: BUILD THE BACKEND
FROM golang:1.23-bookworm AS builder_backend
WORKDIR /home/
COPY --from=builder_frontend /home/ ./
RUN apt-get update > /dev/null && \
    apt-get install -y libvips-dev curl make > /dev/null 2>&1 && \
    apt-get install -y libjpeg-dev libtiff-dev libpng-dev libwebp-dev libraw-dev libheif-dev libgif-dev && \
    make build_init && \
    make build_backend && \
    mkdir -p ./dist/data/state/config/ && \
    cp config/config.json ./dist/data/state/config/config.json

# STEP4: Create the prod image from the build
FROM debian:stable-slim
MAINTAINER mickael@kerjean.me
COPY --from=builder_backend /home/dist/ /app/
# org-mode: html and markdown export, from the checked out source
COPY --from=builder_prepare /home/filestash/server/.assets/emacs/htmlize.el /home/filestash/server/.assets/emacs/ox-gfm.el /usr/share/emacs/site-lisp/
WORKDIR "/app"
RUN apt-get update > /dev/null && \
    apt-get install -y --no-install-recommends apt-utils && \
    apt-get install -y curl emacs-nox ffmpeg zip poppler-utils > /dev/null && \
    # org-mode: pdf export. Everything comes from the signed debian archive, never from
    # unverified downloads, as those binaries are run by the export
    apt-get install -y --no-install-recommends texlive-latex-base texlive-latex-recommended texlive-fonts-recommended lmodern cm-super-minimal tipa > /dev/null && \
    # ulem, wrapfig, sectsty, capt-of and framed only ship in much larger packages, so we only keep
    # their .sty from the .deb that apt-get download has checked against the signed archive index
    mkdir -p /tmp/texlive-extra /usr/local/share/texmf/tex/generic /usr/local/share/texmf/tex/latex && \
    cd /tmp/texlive-extra && \
    apt-get download texlive-plain-generic texlive-latex-extra > /dev/null && \
    for deb in texlive-plain-generic_*.deb texlive-latex-extra_*.deb; do dpkg-deb -x "$deb" ./root || exit 1; done && \
    for pkg in generic/ulem latex/wrapfig latex/sectsty latex/capt-of latex/framed; do cp -r "./root/usr/share/texlive/texmf-dist/tex/$pkg" "/usr/local/share/texmf/tex/$pkg" || exit 1; done && \
    mktexlsr /usr/local/share/texmf > /dev/null && \
    cd /app && rm -rf /tmp/texlive-extra && \
    # Cleanup
    find /usr/share/ -name 'doc' | xargs rm -rf && \
    find /usr/share/emacs -name '*.pbm' | xargs rm -f && \
    find /usr/share/emacs -name '*.png' | xargs rm -f && \
    find /usr/share/emacs -name '*.xpm' | xargs rm -f

RUN useradd filestash && \
    chown -R filestash:filestash /app/ && \
    find /app/data/ -type d -exec chmod 770 {} \; && \
    find /app/data/ -type f -exec chmod 760 {} \; && \
    chmod 730 /app/filestash && \
    rm -rf /var/lib/apt/lists/* && \
    rm -rf /tmp/*

USER filestash
CMD ["/app/filestash"]
EXPOSE 8334