// @ts-check
import { readFileSync } from 'node:fs';
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

const choreoGrammar = JSON.parse(
	readFileSync(new URL('./src/syntax/choreo.tmLanguage.json', import.meta.url), 'utf8'),
);

// https://astro.build/config
export default defineConfig({
	site: 'https://eventsalsa.dev',
	base: '/',
	scopedStyleStrategy: 'where',
	integrations: [
		starlight({
			title: 'eventsalsa',
			description: 'Website and documentation for eventsalsa, a modular Go stack for spec-driven DDD, CQRS, and Event Sourcing.',
			lastUpdated: true,
			disable404Route: true,
			head: [
				{
					tag: 'meta',
					attrs: {
						name: 'go-import',
						content: 'eventsalsa.dev git https://github.com/eventsalsa/eventsalsa',
					},
				},
				{
					tag: 'meta',
					attrs: {
						name: 'go-source',
						content:
							'eventsalsa.dev https://github.com/eventsalsa/eventsalsa https://github.com/eventsalsa/eventsalsa/tree/main{/dir} https://github.com/eventsalsa/eventsalsa/blob/main{/dir}/{file}#L{line}',
					},
				},
			],
			customCss: ['/src/styles/design-theme.css'],
			expressiveCode: {
				shiki: {
					langs: [choreoGrammar],
				},
			},
			components: {
				Header: './src/components/starlight/Header.astro',
				Sidebar: './src/components/starlight/Sidebar.astro',
				Footer: './src/components/starlight/Footer.astro',
			},
			social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/eventsalsa/eventsalsa' }],
			sidebar: [
				{
					label: 'Documentation',
					items: [
						{ label: 'Overview', slug: 'documentation' },
						{ label: 'Getting started', slug: 'documentation/getting-started' },
					],
				},
				{
					label: 'Spec-Driven Development',
					items: [
						{ label: 'AI Kit', slug: 'documentation/components/kit' },
						{ label: 'Choreography', slug: 'documentation/components/choreo' },
					],
				},
				{
					label: 'CQRS',
					items: [
						{ label: 'Core', slug: 'documentation/components/cqrs' },
						{ label: 'Persistence', slug: 'documentation/components/cqrs/persistence' },
						{ label: 'DLQ', slug: 'documentation/components/dlq' },
					],
				},
				{
					label: 'Event Sourcing',
					items: [
						{
							label: 'Understanding event sourcing',
							slug: 'documentation/event-sourcing/understanding-event-sourcing',
						},
						{ label: 'Store', slug: 'documentation/components/store' },
						{ label: 'Snapshot', slug: 'documentation/components/snapshot' },
						{ label: 'Consumer', slug: 'documentation/components/consumer' },
					],
				},
				{
					label: 'Security',
					items: [{ label: 'Encryption', slug: 'documentation/components/encryption' }],
				},
				{
					label: 'Testing',
					items: [{ label: 'Spectest', slug: 'documentation/components/spectest' }],
				},
				{
					label: 'Project',
					items: [
						{ label: 'Contributing', slug: 'documentation/project/contributing' },
						{ label: 'Changelog', slug: 'documentation/project/changelog' },
					],
				},
			],
		}),
	],
});
