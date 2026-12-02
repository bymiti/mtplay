import js from '@eslint/js';
import jsdoc from 'eslint-plugin-jsdoc';
import globals from 'globals';

export default [
  { ignores: ['src/gen/', 'static/dist/', 'test-results/', 'playwright-report/', '.tmp/'] },
  js.configs.recommended,
  jsdoc.configs['flat/recommended'],
  {
    languageOptions: { ecmaVersion: 'latest', sourceType: 'module', globals: { ...globals.browser } },
  },
  {
    files: ['*.config.js', 'test/**/*.js'],
    languageOptions: { globals: { ...globals.node } },
  },
];
