ARG PLAYWRIGHT_VERSION=1.66.0
FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble
ARG PLAYWRIGHT_VERSION
WORKDIR /probe
RUN npm install --ignore-scripts --no-audit --no-fund --no-save playwright-core@${PLAYWRIGHT_VERSION}
COPY browser.ts browser.mts
WORKDIR /consumer
ENTRYPOINT ["node", "/probe/browser.mts"]
