# Only for `make test-browser`. Nothing here is part of the application.
FROM node:24-alpine
RUN apk add --no-cache chromium
WORKDIR /tests
COPY package.json package-lock.json ./
RUN npm ci
COPY *.test.js ./
USER node
CMD ["node", "--test", "--test-concurrency=1", "--test-timeout=60000"]
