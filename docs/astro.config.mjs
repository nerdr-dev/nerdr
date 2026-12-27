// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLinksValidator from 'starlight-links-validator';

// The Pages workflow passes the site's origin and base path, so a custom
// domain set in the repository's Pages settings needs no change here.
// Without them, as in a pull request or locally, the github.io address.
const site = process.env.SITE || 'https://nerdr-dev.github.io';
const base = process.env.SITE ? process.env.BASE || '/' : '/nerdr';

export default defineConfig({
	site,
	base,
	trailingSlash: 'always',
	integrations: [
		starlight({
			title: 'nerdr',
			logo: {
				src: './src/assets/nerdr-glasses.svg',
				alt: 'nerdr',
			},
			description:
				'Run a team of coding agents in their own Git worktrees across one or more repositories, and review their work in one terminal app.',
			favicon: '/favicon.svg',
			head: [
				{
					tag: 'link',
					attrs: { rel: 'preconnect', href: 'https://fonts.googleapis.com' },
				},
				{
					tag: 'link',
					attrs: { rel: 'preconnect', href: 'https://fonts.gstatic.com', crossorigin: '' },
				},
				{
					tag: 'link',
					attrs: {
						rel: 'stylesheet',
						href: 'https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600;700&family=Plus+Jakarta+Sans:wght@400;500;600;700;800&display=swap',
					},
				},
			],
			customCss: ['./src/styles/nerdr.css'],
			social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/nerdr-dev/nerdr' }],
			lastUpdated: true,
			plugins: [starlightLinksValidator({ errorOnRelativeLinks: false })],
			sidebar: [
				{
					label: 'Start here',
					items: ['start/about', 'start/install', 'start/quick-start', 'start/concepts'],
				},
				{
					label: 'Using nerdr',
					items: [
						'use/tabs',
						'use/workbench',
						'use/agents-together',
						'use/code-review',
						'use/tester',
						'use/schedules',
						'use/progress',
						'use/remote',
					],
				},
				{
					label: 'The review panel',
					items: [
						'panel/overview',
						'panel/code-changes',
						'panel/github',
						'panel/tasks',
						'panel/skills',
						'panel/plugins',
						'panel/history',
					],
				},
				{
					label: 'Configure',
					items: ['configure/configuration', 'configure/keyboard', 'configure/agents', 'configure/plugins'],
				},
				{
					label: 'Build on nerdr',
					items: ['api/overview', 'api/connecting', 'api/requests', 'api/events', 'api/servers', 'api/schema', 'api/examples'],
				},
				{
					label: 'Reference',
					items: [
						'reference/agent-commands',
						'reference/security',
						'reference/how-it-works',
						'reference/troubleshooting',
						'reference/development',
					],
				},
			],
		}),
	],
});
