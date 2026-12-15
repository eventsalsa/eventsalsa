import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { resolveRepoRoot } from './changelog.ts';

const FORGE_ASSETS_REL = path.join('forge', 'assets');
const FORGE_ASSETS_GIT_PREFIX = 'forge/assets/';
const PUBLIC_REPO_REMOTE = 'https://github.com/eventsalsa/eventsalsa.git';
const DEFAULT_SITE_URL = 'https://eventsalsa.dev';
const GIT_FETCH_TIMEOUT_MS = 15_000;

export interface ForgeAssetMeta {
	name?: string;
	addon?: string;
	summary?: string;
	description?: string;
	title?: string;
}

export interface ForgeAssetFile {
	path: string;
	url: string;
	category: string;
	bytes: number;
	sha256: string;
	content: string;
	meta: ForgeAssetMeta;
}

export interface ForgeAssetRelease {
	version: string;
	resolvedVersion: string;
	ref: string;
	files: ForgeAssetFile[];
	llmsTxtUrl: string;
	indexUrl: string;
}

export interface ForgeAssetCatalog {
	siteUrl: string;
	baseUrl: string;
	latestVersion: string;
	mainVersion: 'main';
	releases: ForgeAssetRelease[];
}

export interface LoadForgeAssetOptions {
	repoRoot?: string;
	baseUrl?: string;
	siteUrl?: string;
	skipGitFetch?: boolean;
}

interface ParsedSemver {
	major: number;
	minor: number;
	patch: number;
	prerelease: string;
}

function parseSemver(raw: string): ParsedSemver | null {
	const cleaned = raw.trim().replace(/^v/, '');
	const match = cleaned.match(/^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$/);
	if (!match) {
		return null;
	}
	return {
		major: Number.parseInt(match[1], 10),
		minor: Number.parseInt(match[2], 10),
		patch: Number.parseInt(match[3], 10),
		prerelease: match[4] ?? '',
	};
}

export function compareSemverDesc(a: string, b: string): number {
	const pa = parseSemver(a);
	const pb = parseSemver(b);
	if (!pa && !pb) return b.localeCompare(a);
	if (!pa) return 1;
	if (!pb) return -1;
	if (pb.major !== pa.major) return pb.major - pa.major;
	if (pb.minor !== pa.minor) return pb.minor - pa.minor;
	if (pb.patch !== pa.patch) return pb.patch - pa.patch;
	if (pa.prerelease === pb.prerelease) return 0;
	if (pa.prerelease === '') return -1;
	if (pb.prerelease === '') return 1;
	return pb.prerelease.localeCompare(pa.prerelease);
}

function parseMarkdownMeta(markdown: string): ForgeAssetMeta {
	const meta: ForgeAssetMeta = {};
	const normalized = markdown.replace(/\r\n/g, '\n');

	if (normalized.startsWith('---\n')) {
		const end = normalized.indexOf('\n---', 4);
		if (end >= 0) {
			const header = normalized.slice(4, end);
			for (const line of header.split('\n')) {
				const idx = line.indexOf(':');
				if (idx <= 0) continue;
				const key = line.slice(0, idx).trim();
				const rawVal = line.slice(idx + 1).trim();
				const val = rawVal.replace(/^(['"])(.*)\1$/, '$2');
				if (!val) continue;
				if (key === 'name') meta.name = val;
				else if (key === 'addon') meta.addon = val;
				else if (key === 'summary') meta.summary = val;
				else if (key === 'description') meta.description = val;
			}
		}
	}

	const h1Match = normalized.match(/^#\s+(.+)$/m);
	if (h1Match?.[1]) {
		meta.title = h1Match[1].trim();
	}

	return meta;
}

function toCategory(relPath: string): string {
	const slashIdx = relPath.indexOf('/');
	return slashIdx > 0 ? relPath.slice(0, slashIdx) : 'root';
}

function normalizeBasePrefix(baseUrl: string): string {
	const trimmed = baseUrl.trim();
	if (!trimmed || trimmed === '/') return '/';
	return trimmed.endsWith('/') ? trimmed : `${trimmed}/`;
}

function normalizeSiteUrl(siteUrl: string): string {
	return siteUrl.replace(/\/+$/, '');
}

function buildAssetUrl(baseUrl: string, version: string, relPath: string): string {
	const prefix = normalizeBasePrefix(baseUrl);
	return `${prefix}forge@${version}/${relPath}`;
}

function toAbsoluteUrl(siteUrl: string, urlPath: string): string {
	const cleanPath = urlPath.startsWith('/') ? urlPath : `/${urlPath}`;
	return `${normalizeSiteUrl(siteUrl)}${cleanPath}`;
}

function buildVersionsUrl(baseUrl: string): string {
	return `${normalizeBasePrefix(baseUrl)}forge/versions.json`;
}

function makeAssetFiles(
	rawEntries: ReadonlyArray<{ relPath: string; content: string }>,
	version: string,
	baseUrl: string,
): ForgeAssetFile[] {
	return [...rawEntries]
		.sort((a, b) => a.relPath.localeCompare(b.relPath))
		.map(({ relPath, content }) => ({
			path: relPath,
			url: buildAssetUrl(baseUrl, version, relPath),
			category: toCategory(relPath),
			bytes: Buffer.byteLength(content, 'utf8'),
			sha256: createHash('sha256').update(content, 'utf8').digest('hex'),
			content,
			meta: parseMarkdownMeta(content),
		}));
}

function runGit(repoRoot: string, args: string[], timeoutMs?: number): string {
	return execFileSync('git', ['-C', repoRoot, ...args], {
		encoding: 'utf8',
		timeout: timeoutMs,
		env: {
			...process.env,
			GIT_TERMINAL_PROMPT: '0',
		},
		stdio: ['ignore', 'pipe', 'pipe'],
	});
}

function listForgeVersionTags(repoRoot: string): string[] {
	try {
		const out = runGit(repoRoot, ['tag', '-l', 'forge/v*']);
		return out
			.split('\n')
			.map((line) => line.trim())
			.filter((tag) => tag.startsWith('forge/v'));
	} catch {
		return [];
	}
}

function readManifestForgeVersion(repoRoot: string): string | undefined {
	const manifestPath = path.join(repoRoot, '.release-please-manifest.json');
	if (!fs.existsSync(manifestPath)) {
		return undefined;
	}
	try {
		const parsed = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as Record<string, unknown>;
		const raw = parsed.forge;
		if (typeof raw !== 'string' || !raw.trim()) {
			return undefined;
		}
		return `v${raw.trim().replace(/^v/, '')}`;
	} catch {
		return undefined;
	}
}

function hasOriginRemote(repoRoot: string): boolean {
	try {
		runGit(repoRoot, ['remote', 'get-url', 'origin']);
		return true;
	} catch {
		return false;
	}
}

function maybeFetchMissingForgeTags(
	repoRoot: string,
	manifestVersion: string | undefined,
	skipGitFetch: boolean,
): void {
	if (skipGitFetch || process.env.EVENTSALSA_SKIP_GIT_FETCH === '1') {
		return;
	}
	const existing = listForgeVersionTags(repoRoot);
	const expectedTag = manifestVersion ? `forge/${manifestVersion}` : undefined;
	if (existing.length > 0 && (!expectedTag || existing.includes(expectedTag))) {
		return;
	}
	const remote = hasOriginRemote(repoRoot) ? 'origin' : PUBLIC_REPO_REMOTE;
	try {
		runGit(
			repoRoot,
			['fetch', '--no-tags', '--depth=1', remote, 'refs/tags/forge/*:refs/tags/forge/*'],
			GIT_FETCH_TIMEOUT_MS,
		);
	} catch (err) {
		const msg = err instanceof Error ? err.message : String(err);
		console.warn(`forge-assets: unable to fetch forge tags from ${remote}: ${msg}`);
	}
}

function collectWorkingTreeEntries(repoRoot: string): Array<{ relPath: string; content: string }> {
	const assetsRoot = path.join(repoRoot, FORGE_ASSETS_REL);
	if (!fs.existsSync(assetsRoot)) {
		return [];
	}

	const entries: Array<{ relPath: string; content: string }> = [];
	const walk = (dir: string): void => {
		const children = fs.readdirSync(dir, { withFileTypes: true });
		children.sort((a, b) => a.name.localeCompare(b.name));
		for (const child of children) {
			const abs = path.join(dir, child.name);
			if (child.isDirectory()) {
				walk(abs);
			} else if (child.isFile() && child.name.endsWith('.md')) {
				const relPath = path.relative(assetsRoot, abs).split(path.sep).join('/');
				entries.push({
					relPath,
					content: fs.readFileSync(abs, 'utf8'),
				});
			}
		}
	};

	walk(assetsRoot);
	return entries;
}

function collectGitTagEntries(
	repoRoot: string,
	tag: string,
): Array<{ relPath: string; content: string }> {
	const treeOut = runGit(repoRoot, ['ls-tree', '-r', '-z', '--name-only', tag, '--', 'forge/assets']);
	const paths = treeOut
		.split('\0')
		.map((p) => p.trim())
		.filter((p) => p.startsWith(FORGE_ASSETS_GIT_PREFIX) && p.endsWith('.md'))
		.sort((a, b) => a.localeCompare(b));

	return paths.map((gitPath) => ({
		relPath: gitPath.slice(FORGE_ASSETS_GIT_PREFIX.length),
		content: runGit(repoRoot, ['show', `${tag}:${gitPath}`]),
	}));
}

function isHeadReleaseCommit(repoRoot: string): boolean {
	try {
		const subject = runGit(repoRoot, ['log', '-1', '--format=%s']).trim();
		return /^chore(?:\([^)]*\))?:\s*release\b/i.test(subject);
	} catch {
		return false;
	}
}

export function loadForgeAssetCatalog(options: LoadForgeAssetOptions = {}): ForgeAssetCatalog {
	const repoRoot = resolveRepoRoot(options.repoRoot);
	const baseUrl = normalizeBasePrefix(options.baseUrl ?? '/');
	const siteUrl = normalizeSiteUrl(options.siteUrl ?? DEFAULT_SITE_URL);
	const manifestVersion = readManifestForgeVersion(repoRoot);

	maybeFetchMissingForgeTags(repoRoot, manifestVersion, options.skipGitFetch === true);

	const workingEntries = collectWorkingTreeEntries(repoRoot);
	const tagVersions = new Map<string, { ref: string; entries: Array<{ relPath: string; content: string }> }>();

	for (const fullTag of listForgeVersionTags(repoRoot)) {
		const version = fullTag.slice('forge/'.length);
		if (!parseSemver(version)) {
			continue;
		}
		const entries = collectGitTagEntries(repoRoot, fullTag);
		if (entries.length === 0) {
			continue;
		}
		tagVersions.set(version, { ref: fullTag, entries });
	}

	// During the brief window after a release-please PR merges before the tag push completes,
	// materialize the declared manifest release from HEAD so @latest never lags behind.
	if (
		manifestVersion &&
		parseSemver(manifestVersion) &&
		!tagVersions.has(manifestVersion) &&
		workingEntries.length > 0 &&
		isHeadReleaseCommit(repoRoot)
	) {
		tagVersions.set(manifestVersion, {
			ref: 'HEAD',
			entries: workingEntries,
		});
	}

	const sortedReleaseVersions = Array.from(tagVersions.keys()).sort(compareSemverDesc);
	const latestVersion = sortedReleaseVersions[0] ?? 'main';

	const makeRelease = (
		version: string,
		resolvedVersion: string,
		ref: string,
		rawEntries: ReadonlyArray<{ relPath: string; content: string }>,
	): ForgeAssetRelease => ({
		version,
		resolvedVersion,
		ref,
		files: makeAssetFiles(rawEntries, version, baseUrl),
		llmsTxtUrl: buildAssetUrl(baseUrl, version, 'llms.txt'),
		indexUrl: buildAssetUrl(baseUrl, version, 'index.json'),
	});

	const releases: ForgeAssetRelease[] = [];

	const latestSource =
		latestVersion === 'main'
			? { ref: 'main', entries: workingEntries }
			: tagVersions.get(latestVersion);
	if (latestSource && latestSource.entries.length > 0) {
		releases.push(makeRelease('latest', latestVersion, latestSource.ref, latestSource.entries));
	}

	if (workingEntries.length > 0) {
		releases.push(makeRelease('main', 'main', 'main', workingEntries));
	}

	for (const version of sortedReleaseVersions) {
		const source = tagVersions.get(version);
		if (!source) continue;
		releases.push(makeRelease(version, version, source.ref, source.entries));
	}

	return {
		siteUrl,
		baseUrl,
		latestVersion,
		mainVersion: 'main',
		releases,
	};
}

let cachedCatalog: ForgeAssetCatalog | undefined;

export function getCachedForgeAssetCatalog(): ForgeAssetCatalog {
	if (!cachedCatalog) {
		cachedCatalog = loadForgeAssetCatalog();
	}
	return cachedCatalog;
}

export function renderForgeLlmsTxt(
	release: ForgeAssetRelease,
	siteUrl = DEFAULT_SITE_URL,
	baseUrl = '/',
): string {
	const lines: string[] = [
		`# eventsalsa.dev/forge (${release.resolvedVersion})`,
		'',
		`> Raw Markdown rules and workflow skills from \`eventsalsa.dev/forge\` (\`@${release.version}\`, resolved to \`${release.resolvedVersion}\`, source \`${release.ref}\`).`,
		'',
		`- Index JSON: ${toAbsoluteUrl(siteUrl, release.indexUrl)}`,
		`- All Versions: ${toAbsoluteUrl(siteUrl, buildVersionsUrl(baseUrl))}`,
		'',
		'## Files',
		'',
	];

	for (const file of release.files) {
		const absUrl = toAbsoluteUrl(siteUrl, file.url);
		const label = file.meta.name ?? file.meta.title ?? file.path;
		const detail = file.meta.summary ?? file.meta.description ?? '';
		const suffix = detail ? ` — ${detail}` : '';
		const prefix = label !== file.path ? `\`${label}\`` : '';
		lines.push(`- [${file.path}](${absUrl})${prefix ? `: ${prefix}${suffix}` : detail ? `: ${detail}` : ''}`);
	}

	return `${lines.join('\n')}\n`;
}

export function renderForgeIndexJson(
	release: ForgeAssetRelease,
	siteUrl = DEFAULT_SITE_URL,
	baseUrl = '/',
): string {
	const payload = {
		version: release.version,
		resolvedVersion: release.resolvedVersion,
		ref: release.ref,
		llmsTxtUrl: toAbsoluteUrl(siteUrl, release.llmsTxtUrl),
		versionsUrl: toAbsoluteUrl(siteUrl, buildVersionsUrl(baseUrl)),
		files: release.files.map((file) => ({
			path: file.path,
			url: toAbsoluteUrl(siteUrl, file.url),
			category: file.category,
			bytes: file.bytes,
			sha256: file.sha256,
			...(file.meta.name ? { name: file.meta.name } : {}),
			...(file.meta.addon ? { addon: file.meta.addon } : {}),
			...(file.meta.summary ? { summary: file.meta.summary } : {}),
			...(file.meta.description ? { description: file.meta.description } : {}),
			...(file.meta.title ? { title: file.meta.title } : {}),
		})),
	};
	return `${JSON.stringify(payload, null, 2)}\n`;
}

export function renderForgeVersionsJson(catalog: ForgeAssetCatalog): string {
	const payload = {
		latest: catalog.latestVersion,
		main: catalog.mainVersion,
		versions: catalog.releases.map((release) => ({
			version: release.version,
			resolvedVersion: release.resolvedVersion,
			ref: release.ref,
			fileCount: release.files.length,
			llmsTxtUrl: toAbsoluteUrl(catalog.siteUrl, release.llmsTxtUrl),
			indexUrl: toAbsoluteUrl(catalog.siteUrl, release.indexUrl),
		})),
	};
	return `${JSON.stringify(payload, null, 2)}\n`;
}
