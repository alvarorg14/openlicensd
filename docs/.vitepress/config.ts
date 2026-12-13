import yaml from '@rollup/plugin-yaml'
import { defineConfig } from 'vitepress'
import { repoLinksPlugin } from './plugins/repoLinks'

export default defineConfig({
  base: '/openlicensd/',
  title: 'OpenLicensd',
  description: 'Open source license server for creating and validating license keys',
  srcDir: '.',
  srcExclude: ['README.md', 'brand/README.md', 'node_modules/**'],

  ignoreDeadLinks: [
    /^https?:\/\/localhost(?::\d+)?/,
  ],

  head: [
    ['link', { rel: 'icon', href: '/openlicensd/brand/mark-light.svg', type: 'image/svg+xml', media: '(prefers-color-scheme: light)' }],
    ['link', { rel: 'icon', href: '/openlicensd/brand/mark-dark.svg', type: 'image/svg+xml', media: '(prefers-color-scheme: dark)' }],
  ],

  vite: {
    plugins: [
      yaml(),
    ],
  },

  markdown: {
    config(md) {
      md.use(repoLinksPlugin)
    },
  },

  themeConfig: {
    logo: { light: '/brand/mark-light.svg', dark: '/brand/mark-dark.svg' },
    siteTitle: 'OpenLicensd',

    nav: [
      { text: 'Overview', link: '/overview' },
      { text: 'Quick Start', link: '/quickstart' },
      { text: 'API Reference', link: '/api-reference' },
      {
        text: 'GitHub',
        link: 'https://github.com/alvarorg14/openlicensd',
      },
    ],

    sidebar: [
      {
        text: 'Introduction',
        items: [
          { text: 'Home', link: '/' },
          { text: 'Overview', link: '/overview' },
          { text: 'Quick Start', link: '/quickstart' },
          { text: 'Comparison', link: '/comparison' },
          { text: 'Architecture', link: '/architecture' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'API Guide', link: '/api' },
          { text: 'OpenAPI Spec', link: '/api-reference' },
          { text: 'Configuration', link: '/configuration' },
          { text: 'Metrics', link: '/metrics' },
          { text: 'Go SDK', link: '/sdk/go' },
        ],
      },
      {
        text: 'Authentication',
        items: [
          { text: 'OIDC overview', link: '/oidc-sso' },
          { text: 'Getting started', link: '/oidc/getting-started' },
          { text: 'Configuration', link: '/oidc/configuration' },
          { text: 'Google', link: '/oidc/google' },
          { text: 'Microsoft Entra ID', link: '/oidc/microsoft-entra-id' },
          { text: 'Generic providers', link: '/oidc/generic' },
          { text: 'Multiple providers', link: '/oidc/multiple-providers' },
          { text: 'Account linking', link: '/oidc/account-linking' },
          { text: 'Roles and access', link: '/oidc/authorization' },
          { text: 'Migration and upgrades', link: '/oidc/migration' },
          { text: 'Provider transition', link: '/oidc/provider-transition' },
          { text: 'Deployment', link: '/oidc/deployment' },
          { text: 'Security', link: '/oidc/security' },
          { text: 'Troubleshooting', link: '/oidc/troubleshooting' },
          { text: 'Compatibility', link: '/oidc/compatibility' },
          { text: 'Hosted validation', link: '/oidc/hosted-validation' },
        ],
      },
      {
        text: 'Integrations',
        items: [
          { text: 'Harbor Registry', link: '/harbor-registry-credentials' },
        ],
      },
      {
        text: 'Operations',
        items: [
          { text: 'Deployment', link: '/deployment' },
          { text: 'Security Hardening', link: '/security-hardening' },
          { text: 'Production Checklist', link: '/production-checklist' },
          { text: 'Upgrade', link: '/upgrade' },
          { text: 'Backup & Restore', link: '/backup-restore' },
          { text: 'Scaling', link: '/scaling' },
          { text: 'Troubleshooting', link: '/troubleshooting' },
        ],
      },
      {
        text: 'Project',
        items: [
          { text: 'Changelog', link: '/changelog' },
          { text: 'Compatibility', link: '/compatibility' },
          { text: 'Contributing', link: '/contributing' },
          { text: 'Support', link: '/support' },
        ],
      },
    ],

    socialLinks: [
      { icon: 'github', link: 'https://github.com/alvarorg14/openlicensd' },
    ],

    search: {
      provider: 'local',
    },

    editLink: {
      pattern: 'https://github.com/alvarorg14/openlicensd/edit/main/:path',
      text: 'Edit this page on GitHub',
    },

    footer: {
      message: 'Apache License 2.0',
      copyright: 'OpenLicensd contributors',
    },
  },

  sitemap: {
    hostname: 'https://alvarorg14.github.io',
  },
})
