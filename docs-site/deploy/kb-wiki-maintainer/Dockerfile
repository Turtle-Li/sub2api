ARG BASE_IMAGE=docker.m.daocloud.io/library/node:22-alpine
FROM ${BASE_IMAGE}
RUN apk add --no-cache git curl
WORKDIR /app
COPY package.json ./
COPY src/ ./src/
USER node
EXPOSE 18083
CMD ["node", "src/server.mjs"]
