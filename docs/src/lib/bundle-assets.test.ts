import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import worker from '../../worker/index.ts';
import {
	loadBundleCatalog,
	renderBundleIndexJson,
	renderBundleLlmsTxt,
	renderBundleVersionsJson,
} from './bundle-assets.ts';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');

function git(dir: string, ...args: string[]): string {
	return execFileSync('git', ['-C', dir, ...args], {
		encoding: 'utf8',
		stdio: ['ignore', 'pipe', 'pipe'],
	});
}

function writeTextFile(root: string, rel: string, content: string): void {
	const full = path.join(root, rel);
	fs.mkdirSync(path.dirname(full), { recursive: true });
	fs.writeFileSync(full, content, 'utf8');
}

function initGitRepo(dir: string): void {
	git(dir, 'init', '-b', 'main');
	git(dir, 'config', 'user.email', 'docs@eventsalsa.dev');
	git(dir, 'config', 'user.name', 'Docs Test');
	git(dir, 'config', 'commit.gpgsign', 'false');
	git(dir, 'config', 'tag.gpgsign', 'false');
	git(dir, 'config', 'tag.forceSignAnnotated', 'false');
}

test('loadBundleCatalog loads real monorepo styles and addons cleanly', () => {
	const stylesCatalog = loadBundleCatalog('style', { repoRoot, skipGitFetch: true });
	assert.deepEqual(
		stylesCatalog.items.map((i) => i.name),
		['timba'],
	);
	const timba = stylesCatalog.items[0];
	assert.ok(timba);
	const timbaMain = timba.releases.find((r) => r.version === 'main');
	assert.ok(timbaMain);
	assert.equal(timbaMain.bundleParam, 'timba@main');
	assert.ok(timbaMain.files.some((f) => f.path === 'rules/eventsalsa.md'));
	assert.equal(
		timbaMain.files.filter((f) => f.category === 'skills' && f.path.endsWith('/SKILL.md')).length,
		16,
	);
	assert.equal(
		timbaMain.files.filter((f) => f.category === 'workflow').length,
		5,
	);

	const stylesVersions = JSON.parse(renderBundleVersionsJson(stylesCatalog)) as {
		schema_version: number;
		kind: string;
		items: Array<{ name: string; latest: string; versions: string[] }>;
	};
	assert.equal(stylesVersions.schema_version, 1);
	assert.equal(stylesVersions.kind, 'style');
	assert.equal(stylesVersions.items[0]?.name, 'timba');
	// Before initial release tag exists, versions must be empty (no "main").
	assert.ok(!stylesVersions.items[0]?.versions.includes('main'));

	const addonsCatalog = loadBundleCatalog('addon', { repoRoot, skipGitFetch: true });
	assert.deepEqual(
		addonsCatalog.items.map((i) => i.name),
		['fx', 'guided-review', 'monorepo', 'openapi-ogen', 'pr-workflows', 'storming', 'ux'],
	);
	const expectedWorkflowCounts: Record<string, number> = {
		'openapi-ogen': 5,
		fx: 2,
		monorepo: 3,
		'guided-review': 0,
	};
	for (const [addonName, wantCount] of Object.entries(expectedWorkflowCounts)) {
		const item = addonsCatalog.items.find((i) => i.name === addonName);
		assert.ok(item, `missing addon ${addonName}`);
		const mainRel = item.releases.find((r) => r.version === 'main');
		assert.ok(mainRel, `missing main release for ${addonName}`);
		assert.equal(
			mainRel.files.filter((f) => f.category === 'workflow').length,
			wantCount,
			`unexpected workflow count for ${addonName}`,
		);
	}

	const openapi = addonsCatalog.items.find((i) => i.name === 'openapi-ogen');
	assert.ok(openapi);
	const openapiMain = openapi.releases.find((r) => r.version === 'main');
	assert.ok(openapiMain);
	const oapiLlms = renderBundleLlmsTxt('addon', openapi, openapiMain, addonsCatalog.siteUrl, addonsCatalog.baseUrl);
	assert.match(oapiLlms, /https:\/\/eventsalsa\.dev\/addons\/openapi-ogen@main\/workflow\/gate1\.md/);
	const oapiIdx = JSON.parse(
		renderBundleIndexJson('addon', openapi, openapiMain, addonsCatalog.siteUrl, addonsCatalog.baseUrl),
	) as { files: Array<{ path: string; category: string }> };
	assert.ok(oapiIdx.files.some((f) => f.path === 'workflow/gate1.md' && f.category === 'workflow'));

	const guided = addonsCatalog.items.find((i) => i.name === 'guided-review');
	assert.ok(guided);
	const guidedMain = guided.releases.find((r) => r.version === 'main');
	assert.ok(guidedMain);
	assert.ok(guidedMain.files.some((f) => f.path === 'skills/eventsalsa-guided-review/SKILL.md'));
	assert.ok(guidedMain.files.some((f) => f.path === 'skills/eventsalsa-guided-review/references/cli-review.md'));

	const llms = renderBundleLlmsTxt('addon', guided, guidedMain, addonsCatalog.siteUrl, addonsCatalog.baseUrl);
	assert.match(llms, /# eventsalsa\.dev\/addons\/guided-review/);
	assert.match(llms, /https:\/\/eventsalsa\.dev\/addons\/guided-review@main\/skills\/eventsalsa-guided-review\/SKILL\.md/);

	const idx = JSON.parse(
		renderBundleIndexJson('addon', guided, guidedMain, addonsCatalog.siteUrl, addonsCatalog.baseUrl),
	) as { schema_version: number; kind: string; name: string; files: Array<{ path: string }> };
	assert.equal(idx.schema_version, 1);
	assert.equal(idx.kind, 'addon');
	assert.equal(idx.name, 'guided-review');
	assert.equal(idx.files.length, 2);
});

test('loadBundleCatalog tracks tagged semver releases without main or leading v in versions.json', () => {
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'bundle-assets-tags-'));
	try {
		initGitRepo(tmp);
		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "styles/timba": "0.2.0"\n}\n');
		writeTextFile(
			tmp,
			'styles/timba/bundle.json',
			JSON.stringify({ schema_version: 1, kind: 'style', name: 'timba', description: 'Timba style' }),
		);
		writeTextFile(tmp, 'styles/timba/rules/eventsalsa.md', '# Rules v0.2.0\n');
		writeTextFile(
			tmp,
			'styles/timba/skills/eventsalsa-alpha/SKILL.md',
			'---\nname: eventsalsa-alpha\ndescription: Alpha\n---\n',
		);
		git(tmp, 'add', '.');
		git(tmp, 'commit', '-m', 'chore: release v0.2.0');
		git(tmp, 'tag', 'styles/timba/v0.2.0');

		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "styles/timba": "0.10.0"\n}\n');
		writeTextFile(tmp, 'styles/timba/rules/eventsalsa.md', '# Rules v0.10.0\n');
		writeTextFile(tmp, 'styles/timba/workflow/gate1.md', '- Gate 1 v0.10.0\n');
		git(tmp, 'add', '-A');
		git(tmp, 'commit', '-m', 'chore: release v0.10.0');
		git(tmp, 'tag', 'styles/timba/v0.10.0');

		// Working-tree-only change.
		writeTextFile(tmp, 'styles/timba/rules/eventsalsa.md', '# Rules main\n');

		const catalog = loadBundleCatalog('style', { repoRoot: tmp, skipGitFetch: true });
		const timba = catalog.items[0];
		assert.ok(timba);
		assert.equal(timba.latestVersion, '0.10.0');
		assert.deepEqual(timba.versions, ['0.10.0', '0.2.0']);
		assert.deepEqual(
			timba.releases.map((r) => r.bundleParam),
			['timba@latest', 'timba@main', 'timba@v0.10.0', 'timba@v0.2.0'],
		);

		const versionsDoc = JSON.parse(renderBundleVersionsJson(catalog)) as {
			items: Array<{ latest: string; versions: string[] }>;
		};
		assert.equal(versionsDoc.items[0]?.latest, '0.10.0');
		assert.deepEqual(versionsDoc.items[0]?.versions, ['0.10.0', '0.2.0']);

		const v020 = timba.releases.find((r) => r.bundleParam === 'timba@v0.2.0');
		const v0100 = timba.releases.find((r) => r.bundleParam === 'timba@v0.10.0');
		const latest = timba.releases.find((r) => r.bundleParam === 'timba@latest');
		const main = timba.releases.find((r) => r.bundleParam === 'timba@main');
		assert.ok(v020 && v0100 && latest && main);
		assert.equal(v020.files.find((f) => f.path === 'rules/eventsalsa.md')?.content, '# Rules v0.2.0\n');
		assert.equal(v020.files.filter((f) => f.category === 'workflow').length, 0);
		assert.equal(v0100.files.find((f) => f.path === 'rules/eventsalsa.md')?.content, '# Rules v0.10.0\n');
		assert.equal(v0100.files.find((f) => f.path === 'workflow/gate1.md')?.content, '- Gate 1 v0.10.0\n');
		assert.equal(latest.files.find((f) => f.path === 'rules/eventsalsa.md')?.content, '# Rules v0.10.0\n');
		assert.equal(latest.files.find((f) => f.path === 'workflow/gate1.md')?.content, '- Gate 1 v0.10.0\n');
		assert.equal(main.files.find((f) => f.path === 'rules/eventsalsa.md')?.content, '# Rules main\n');
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
});

test('loadBundleCatalog materializes pre-tag manifest version only on chore: release commits', () => {
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'bundle-assets-release-fallback-'));
	try {
		initGitRepo(tmp);
		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "addons/fx": "0.0.1"\n}\n');
		writeTextFile(
			tmp,
			'addons/fx/bundle.json',
			JSON.stringify({ schema_version: 1, kind: 'addon', name: 'fx', description: 'Fx add-on' }),
		);
		writeTextFile(
			tmp,
			'addons/fx/skills/eventsalsa-fx/SKILL.md',
			'---\nname: eventsalsa-fx\ndescription: Fx v0.0.1\n---\n\n# Fx v0.0.1\n',
		);
		git(tmp, 'add', '.');
		git(tmp, 'commit', '-m', 'chore: release addons/fx v0.0.1');

		const releaseCatalog = loadBundleCatalog('addon', { repoRoot: tmp, skipGitFetch: true });
		const releaseFx = releaseCatalog.items[0];
		assert.ok(releaseFx);
		assert.equal(releaseFx.latestVersion, '0.0.1');
		assert.deepEqual(releaseFx.versions, ['0.0.1']);
		const v001 = releaseFx.releases.find((r) => r.bundleParam === 'fx@v0.0.1');
		assert.ok(v001);
		assert.equal(
			v001.files.find((f) => f.path === 'skills/eventsalsa-fx/SKILL.md')?.content,
			'---\nname: eventsalsa-fx\ndescription: Fx v0.0.1\n---\n\n# Fx v0.0.1\n',
		);
		const versionsDoc = JSON.parse(renderBundleVersionsJson(releaseCatalog)) as {
			items: Array<{ latest: string; versions: string[] }>;
		};
		assert.equal(versionsDoc.items[0]?.latest, '0.0.1');
		assert.deepEqual(versionsDoc.items[0]?.versions, ['0.0.1']);

		// Control case: a non-release commit must NOT synthesize an untagged manifest version.
		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "addons/fx": "0.0.2"\n}\n');
		writeTextFile(
			tmp,
			'addons/fx/skills/eventsalsa-fx/SKILL.md',
			'---\nname: eventsalsa-fx\ndescription: Fx WIP\n---\n\n# Fx WIP\n',
		);
		git(tmp, 'add', '.');
		git(tmp, 'commit', '-m', 'feat(addons): work in progress');

		const wipCatalog = loadBundleCatalog('addon', { repoRoot: tmp, skipGitFetch: true });
		const wipFx = wipCatalog.items[0];
		assert.ok(wipFx);
		assert.equal(wipFx.latestVersion, '');
		assert.deepEqual(wipFx.versions, []);
		assert.equal(wipFx.releases.find((r) => r.bundleParam === 'fx@v0.0.2'), undefined);
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
});

test('worker serves /styles and /addons raw endpoints with proper headers and %40 redirects', async () => {
	const mockAssets = {
		async fetch(input: Request | string): Promise<Response> {
			const reqUrl = typeof input === 'string' ? input : input.url;
			const pathname = new URL(reqUrl).pathname;
			if (pathname === '/styles/timba@main/rules/eventsalsa.md') {
				return new Response(null, {
					status: 307,
					headers: { location: '/styles/timba%40main/rules/eventsalsa.md' },
				});
			}
			if (pathname === '/styles/timba%40main/rules/eventsalsa.md') {
				return new Response('# Timba Rules\n', { status: 200 });
			}
			if (pathname === '/styles/timba@v0.0.1/llms.txt') {
				return new Response('# timba llms\n', { status: 200 });
			}
			if (pathname === '/styles/versions.json') {
				return new Response('{"schema_version":1,"kind":"style","items":[]}\n', { status: 200 });
			}
			if (pathname === '/addons/versions.json') {
				return new Response('{"schema_version":1,"kind":"addon","items":[]}\n', { status: 200 });
			}
			if (pathname === '/addons/guided-review@latest/index.json') {
				return new Response('{}\n', { status: 200 });
			}
			if (pathname === '/addons/guided-review%40v0.0.1/skills/eventsalsa-guided-review/SKILL.md') {
				return new Response('# Guided Review\n', { status: 200 });
			}
			if (pathname === '/styles/timba@main/workflow/gate1.md') {
				return new Response(null, {
					status: 307,
					headers: { location: '/styles/timba%40main/workflow/gate1.md' },
				});
			}
			if (pathname === '/styles/timba%40main/workflow/gate1.md') {
				return new Response('- Gate 1 main\n', { status: 200 });
			}
			if (pathname === '/addons/openapi-ogen@v0.0.1/workflow/gate1.md') {
				return new Response('- OpenAPI Gate 1\n', { status: 200 });
			}
			return new Response('Not found', { status: 404, headers: { 'content-type': 'text/html' } });
		},
	};

	const mainStyle = await worker.fetch(
		new Request('https://eventsalsa.dev/styles/timba@main/rules/eventsalsa.md'),
		{ ASSETS: mockAssets },
	);
	assert.equal(mainStyle.status, 200);
	assert.equal(mainStyle.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(mainStyle.headers.get('cache-control'), 'public, max-age=300');
	assert.equal(mainStyle.headers.get('access-control-allow-origin'), '*');
	assert.equal(await mainStyle.text(), '# Timba Rules\n');

	const taggedLlms = await worker.fetch(
		new Request('https://eventsalsa.dev/styles/timba@v0.0.1/llms.txt'),
		{ ASSETS: mockAssets },
	);
	assert.equal(taggedLlms.status, 200);
	assert.equal(taggedLlms.headers.get('content-type'), 'text/plain; charset=utf-8');
	assert.equal(taggedLlms.headers.get('cache-control'), 'public, max-age=3600');

	const stylesVersions = await worker.fetch(
		new Request('https://eventsalsa.dev/styles/versions.json'),
		{ ASSETS: mockAssets },
	);
	assert.equal(stylesVersions.status, 200);
	assert.equal(stylesVersions.headers.get('content-type'), 'application/json; charset=utf-8');
	assert.equal(stylesVersions.headers.get('cache-control'), 'public, max-age=300');

	const addonsVersions = await worker.fetch(
		new Request('https://eventsalsa.dev/addons/versions.json'),
		{ ASSETS: mockAssets },
	);
	assert.equal(addonsVersions.status, 200);
	assert.equal(addonsVersions.headers.get('cache-control'), 'public, max-age=300');

	const addonLatest = await worker.fetch(
		new Request('https://eventsalsa.dev/addons/guided-review@latest/index.json'),
		{ ASSETS: mockAssets },
	);
	assert.equal(addonLatest.status, 200);
	assert.equal(addonLatest.headers.get('content-type'), 'application/json; charset=utf-8');
	assert.equal(addonLatest.headers.get('cache-control'), 'public, max-age=300');

	const addonTagged = await worker.fetch(
		new Request('https://eventsalsa.dev/addons/guided-review%40v0.0.1/skills/eventsalsa-guided-review/SKILL.md'),
		{ ASSETS: mockAssets },
	);
	assert.equal(addonTagged.status, 200);
	assert.equal(addonTagged.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(addonTagged.headers.get('cache-control'), 'public, max-age=3600');

	const styleWorkflow = await worker.fetch(
		new Request('https://eventsalsa.dev/styles/timba@main/workflow/gate1.md'),
		{ ASSETS: mockAssets },
	);
	assert.equal(styleWorkflow.status, 200);
	assert.equal(styleWorkflow.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(styleWorkflow.headers.get('cache-control'), 'public, max-age=300');
	assert.equal(await styleWorkflow.text(), '- Gate 1 main\n');

	const addonWorkflow = await worker.fetch(
		new Request('https://eventsalsa.dev/addons/openapi-ogen@v0.0.1/workflow/gate1.md'),
		{ ASSETS: mockAssets },
	);
	assert.equal(addonWorkflow.status, 200);
	assert.equal(addonWorkflow.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(addonWorkflow.headers.get('cache-control'), 'public, max-age=3600');
	assert.equal(await addonWorkflow.text(), '- OpenAPI Gate 1\n');
});
