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
      head: [
        {
          tag: 'script',
          content: `document.addEventListener('DOMContentLoaded', () => {
            document.querySelectorAll('.sl-markdown-content table').forEach((table) => {
              if (table.parentElement?.classList.contains('table-scroll-container')) return;
              const wrapper = document.createElement('div');
              wrapper.className = 'table-scroll-container';
              wrapper.tabIndex = 0;
              wrapper.setAttribute('role', 'region');
              wrapper.setAttribute('aria-label', 'Scrollable data table');
              table.parentNode?.insertBefore(wrapper, table);
              wrapper.appendChild(table);
            });
          });`,
        },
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
