import { defineConfig } from 'vitest/config';
import { join } from 'node:path';

export default defineConfig({
  resolve: {
    // The real `vscode` module exists only inside the editor; tests use a stub.
    alias: { vscode: join(__dirname, 'test', 'vscode-stub.ts') },
  },
});
