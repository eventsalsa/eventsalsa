import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import worker from '../../worker/index.ts';
import {
	compareSemverDesc,
	loadKitAssetCatalog,
	renderKitIndexJson,
	renderKitLlmsTxt,
	renderKitVersionsJson,
} from './kit-assets.ts';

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

test('loadKitAssetCatalog loads real monorepo @latest and @main cleanly', () => {
	const catalog = loadKitAssetCatalog({ repoRoot, skipGitFetch: true });

	const versions = catalog.releases.map((r) => r.version);
	assert.equal(versions[0], 'latest');
	assert.equal(versions[1], 'main');
	if (catalog.latestVersion !== 'main') {
		assert.ok(versions.includes(catalog.latestVersion));
	}

	const latest = catalog.releases.find((r) => r.version === 'latest');
	const main = catalog.releases.find((r) => r.version === 'main');
	assert.ok(latest && main);

	assert.equal(latest.resolvedVersion, catalog.latestVersion);
	assert.ok(main.files.some((f) => f.path === 'rules/eventsalsa.md'));
	assert.ok(main.files.some((f) => f.path === 'addons/pr-workflows/SKILL.md'));
	assert.ok(latest.files.some((f) => f.path === 'rules/eventsalsa.md'));

	const versionsDoc = JSON.parse(renderKitVersionsJson(catalog)) as {
		latest: string;
		main: string;
		versions: Array<{ version: string; fileCount: number }>;
	};
	assert.equal(versionsDoc.latest, catalog.latestVersion);
	assert.equal(versionsDoc.main, 'main');
	assert.equal(versionsDoc.versions.length, catalog.releases.length);

	const mainIndex = JSON.parse(renderKitIndexJson(main, catalog.siteUrl, catalog.baseUrl)) as {
		files: Array<{ path: string; url: string; name?: string }>;
	};
	const prWorkflowEntry = mainIndex.files.find((f) => f.path === 'addons/pr-workflows/SKILL.md');
	assert.ok(prWorkflowEntry);
	assert.equal(prWorkflowEntry.name, 'eventsalsa-pr-workflows');
	assert.equal(prWorkflowEntry.url, 'https://eventsalsa.dev/kit@main/addons/pr-workflows/SKILL.md');

	const llms = renderKitLlmsTxt(latest, catalog.siteUrl, catalog.baseUrl);
	assert.match(llms, /# eventsalsa\.dev\/kit \(/);
	assert.match(llms, /https:\/\/eventsalsa\.dev\/kit@latest\/rules\/eventsalsa\.md/);
});

test('loadKitAssetCatalog automatically reflects added, changed, and deleted markdown files', () => {
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'kit-assets-dynamic-'));
	try {
		initGitRepo(tmp);
		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "kit": "0.2.0"\n}\n');
		writeTextFile(tmp, 'kit/assets/rules/eventsalsa.md', '# Rules v1\n');
		writeTextFile(
			tmp,
			'kit/assets/addons/alpha/SKILL.md',
			'---\nname: eventsalsa-alpha\nsummary: Alpha skill\n---\n\n# Alpha\n',
		);
		git(tmp, 'add', '.');
		git(tmp, 'commit', '-m', 'chore: release v0.2.0');
		git(tmp, 'tag', '-a', 'kit/v0.2.0', '-m', 'release v0.2.0');

		// Tag historical empty kit commit (should be ignored cleanly) and future higher-minor version test.
		writeTextFile(tmp, '.release-please-manifest.json', '{\n  "kit": "0.10.0"\n}\n');
		writeTextFile(tmp, 'kit/assets/rules/eventsalsa.md', '# Rules v2\n');
		writeTextFile(tmp, 'kit/assets/prompts/review.md', '# Review Prompt\n');
		fs.rmSync(path.join(tmp, 'kit/assets/addons/alpha/SKILL.md'));
		git(tmp, 'add', '-A');
		git(tmp, 'commit', '-m', 'chore: release v0.10.0');
		git(tmp, 'tag', 'kit/v0.10.0');

		// Modify working tree only (@main advances ahead of @latest).
		writeTextFile(tmp, 'kit/assets/skills/new-skill/SKILL.md', '---\nname: eventsalsa-new\n---\n');

		const catalog = loadKitAssetCatalog({ repoRoot: tmp, skipGitFetch: true });
		assert.equal(catalog.latestVersion, 'v0.10.0');
		assert.deepEqual(
			catalog.releases.map((r) => r.version),
			['latest', 'main', 'v0.10.0', 'v0.2.0'],
		);

		const main = catalog.releases.find((r) => r.version === 'main');
		const v010 = catalog.releases.find((r) => r.version === 'v0.10.0');
		const v020 = catalog.releases.find((r) => r.version === 'v0.2.0');
		assert.ok(main && v010 && v020);

		assert.deepEqual(
			v020.files.map((f) => f.path),
			['addons/alpha/SKILL.md', 'rules/eventsalsa.md'],
		);
		assert.deepEqual(
			v010.files.map((f) => f.path),
			['prompts/review.md', 'rules/eventsalsa.md'],
		);
		assert.deepEqual(
			main.files.map((f) => f.path),
			['prompts/review.md', 'rules/eventsalsa.md', 'skills/new-skill/SKILL.md'],
		);
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
});

test('loadKitAssetCatalog handles pre-tag release commit and shallow-clone tag fetch', () => {
	const upstream = fs.mkdtempSync(path.join(os.tmpdir(), 'kit-assets-upstream-'));
	const shallow = fs.mkdtempSync(path.join(os.tmpdir(), 'kit-assets-shallow-'));
	try {
		initGitRepo(upstream);
		writeTextFile(upstream, '.release-please-manifest.json', '{\n  "kit": "0.0.1"\n}\n');
		writeTextFile(upstream, 'kit/assets/rules/eventsalsa.md', '# Upstream v0.0.1\n');
		git(upstream, 'add', '.');
		git(upstream, 'commit', '-m', 'feat: initial');
		git(upstream, 'tag', 'kit/v0.0.1');

		writeTextFile(upstream, '.release-please-manifest.json', '{\n  "kit": "0.0.2"\n}\n');
		writeTextFile(upstream, 'kit/assets/rules/eventsalsa.md', '# Upstream v0.0.2\n');
		git(upstream, 'add', '.');
		git(upstream, 'commit', '-m', 'chore: release main');

		// Shallow clone without tags triggers tag fetch AND release-commit manifest resolution.
		execFileSync('git', ['clone', '--depth=1', '--no-tags', `file://${upstream}`, shallow], {
			stdio: 'ignore',
		});

		const catalog = loadKitAssetCatalog({ repoRoot: shallow, skipGitFetch: false });
		assert.equal(catalog.latestVersion, 'v0.0.2');
		assert.deepEqual(
			catalog.releases.map((r) => r.version),
			['latest', 'main', 'v0.0.2', 'v0.0.1'],
		);
		const v001 = catalog.releases.find((r) => r.version === 'v0.0.1');
		assert.equal(v001?.files[0]?.content, '# Upstream v0.0.1\n');
	} finally {
		fs.rmSync(upstream, { recursive: true, force: true });
		fs.rmSync(shallow, { recursive: true, force: true });
	}
});

test('compareSemverDesc orders versions accurately', () => {
	const sorted = ['v0.2.0', 'v0.10.0', 'v0.0.1', 'v0.2.0-rc.1'].sort(compareSemverDesc);
	assert.deepEqual(sorted, ['v0.10.0', 'v0.2.0', 'v0.2.0-rc.1', 'v0.0.1']);
});

test('worker serves kit raw endpoints with proper headers and preserves go-get=1', async () => {
	const mockAssets = {
		async fetch(input: Request | string): Promise<Response> {
			const reqUrl = typeof input === 'string' ? input : input.url;
			const pathname = new URL(reqUrl).pathname;
			if (pathname === '/kit@latest/rules/eventsalsa.md') {
				return new Response(null, {
					status: 307,
					headers: { location: '/kit%40latest/rules/eventsalsa.md' },
				});
			}
			if (pathname === '/kit%40latest/rules/eventsalsa.md') {
				return new Response('# Rules\n', { status: 200, headers: { 'content-type': 'text/plain' } });
			}
			if (pathname === '/kit%40main/rules/eventsalsa.md') {
				return new Response('# Main Rules\n', { status: 200 });
			}
			if (pathname === '/kit@v0.0.2/llms.txt') {
				return new Response('# llms\n', { status: 200 });
			}
			if (pathname === '/kit/versions.json') {
				return new Response('{}\n', { status: 200 });
			}
			return new Response('Not found', { status: 404, headers: { 'content-type': 'text/html' } });
		},
	};

	const mdRes = await worker.fetch(new Request('https://eventsalsa.dev/kit@latest/rules/eventsalsa.md'), {
		ASSETS: mockAssets,
	});
	assert.equal(mdRes.status, 200);
	assert.equal(mdRes.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(mdRes.headers.get('cache-control'), 'public, max-age=300');
	assert.equal(mdRes.headers.get('access-control-allow-origin'), '*');
	assert.equal(await mdRes.text(), '# Rules\n');

	const mdHeadRes = await worker.fetch(
		new Request('https://eventsalsa.dev/kit%40main/rules/eventsalsa.md', { method: 'HEAD' }),
		{ ASSETS: mockAssets },
	);
	assert.equal(mdHeadRes.status, 200);
	assert.equal(mdHeadRes.headers.get('content-type'), 'text/markdown; charset=utf-8');
	assert.equal(mdHeadRes.headers.get('cache-control'), 'public, max-age=300');
	assert.equal(await mdHeadRes.text(), '');

	const llmsRes = await worker.fetch(new Request('https://eventsalsa.dev/kit@v0.0.2/llms.txt'), {
		ASSETS: mockAssets,
	});
	assert.equal(llmsRes.status, 200);
	assert.equal(llmsRes.headers.get('content-type'), 'text/plain; charset=utf-8');
	assert.equal(llmsRes.headers.get('cache-control'), 'public, max-age=3600');

	const versionsRes = await worker.fetch(new Request('https://eventsalsa.dev/kit/versions.json'), {
		ASSETS: mockAssets,
	});
	assert.equal(versionsRes.status, 200);
	assert.equal(versionsRes.headers.get('content-type'), 'application/json; charset=utf-8');
	assert.equal(versionsRes.headers.get('cache-control'), 'public, max-age=300');

	const missingRes = await worker.fetch(new Request('https://eventsalsa.dev/kit@latest/missing.md'), {
		ASSETS: mockAssets,
	});
	assert.equal(missingRes.status, 404);
	assert.equal(missingRes.headers.get('content-type'), 'text/html');

	const goGetRes = await worker.fetch(new Request('https://eventsalsa.dev/kit?go-get=1'), {
		ASSETS: mockAssets,
	});
	assert.equal(goGetRes.status, 200);
	assert.match(await goGetRes.text(), /<meta name="go-import"/);
});
