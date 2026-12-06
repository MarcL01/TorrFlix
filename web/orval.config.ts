import { defineConfig } from 'orval'

// Source of truth is the Huma OpenAPI spec, dumped by `go run ./cmd/torrflix openapi`.
export default defineConfig({
  torrflix: {
    input: { target: './openapi.json' },
    output: {
      target: './src/api/gen/torrflix.ts',
      schemas: './src/api/gen/model',
      client: 'react-query',
      httpClient: 'fetch',
      mode: 'tags-split',
      packageJson: './package.json',
      clean: true,
      override: {
        mutator: { path: './src/api/fetcher.ts', name: 'apiFetch' },
        query: { version: 5 },
      },
    },
    hooks: { afterAllFilesWrite: 'node src/api/postgen.mjs' },
  },
})
