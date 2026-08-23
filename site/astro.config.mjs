// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

export default defineConfig({
  site: 'https://ghchinoy.github.io',
  base: '/mcp-server-go-template',
  integrations: [
    starlight({
      title: 'Go MCP Server Template',
      description: 'Production-grade, dual-transport, zero-trust Model Context Protocol server template in Go',
      logo: {
        src: './public/favicon.svg',
      },
      social: [
        {
          icon: 'github',
          label: 'GitHub',
          href: 'https://github.com/ghchinoy/mcp-server-go-template',
        },
      ],
      customCss: [
        './src/styles/custom.css',
      ],
      sidebar: [
        {
          label: 'Guides',
          items: [{ autogenerate: { directory: 'guides' } }],
        },
        {
          label: 'Reference',
          items: [{ autogenerate: { directory: 'reference' } }],
        },
      ],
    }),
  ],
});
