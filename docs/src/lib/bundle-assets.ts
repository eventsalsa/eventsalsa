import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { resolveRepoRoot } from './changelog.ts';

export type BundleKind = 'style' | 'addon';

const PUBLIC_REPO_REMOTE = 'https://github.com/eventsalsa/eventsalsa.git';
const DEFAULT_SITE_URL = 'https://eventsalsa.dev';
const GIT_FETCH_TIMEOUT_MS = 15_000;

export interface BundleAssetMeta {
	name?: string;
	summary?: string;
	description?: string;
	title?: string;
}

export interface BundleAssetFile {
	path: string;
	url: string;
	category: string;
	bytes: number;
	sha256: string;
	content: string;
	meta: BundleAssetMeta;
}

export interface BundleAssetRelease {
	name: string;
	version: string; // "latest", "main", or "vX.Y.Z"
	resolvedVersion: string; // "vX.Y.Z" or "main"
	ref: string;
	bundleParam: string; // `${name}@${version}`
	files: BundleAssetFile[];
	llmsTxtUrl: string;
	indexUrl: string;
}

export interface BundleCatalogItem {
	name: string;
	description: string;
	latestVersion: string; // bare semver "X.Y.Z" or "" when unreleased
	versions: string[]; // bare semver strings sorted desc (no "main", no leading "v")
	releases: BundleAssetRelease[];
}

export interface BundleCatalog {
	kind: BundleKind;
	rootDirName: 'styles' | 'addons';
	siteUrl: string;
	baseUrl: string;
	items: BundleCatalogItem[];
}

export interface LoadBundleCatalogOptions {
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

interface BundleConfigFile {
	schema_version?: number;
	kind?: string;
	name?: string;
	description?: string;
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

function stripLeadingV(version: string): string {
	return version.trim().replace(/^v/, '');
}

function rootDirNameFor(kind: BundleKind): 'styles' | 'addons' {
	return kind === 'style' ? 'styles' : 'addons';
}

function normalizeBasePrefix(baseUrl: string): string {
	const trimmed = baseUrl.trim();
	if (!trimmed || trimmed === '/') return '/';
	return trimmed.endsWith('/') ? trimmed : `${trimmed}/`;
}

function normalizeSiteUrl(siteUrl: string): string {
	return siteUrl.replace(/\/+$/, '');
}

function toAbsoluteUrl(siteUrl: string, urlPath: string): string {
	const cleanPath = urlPath.startsWith('/') ? urlPath : `/${urlPath}`;
	return `${normalizeSiteUrl(siteUrl)}${cleanPath}`;
}

function buildBundleVersionsUrl(baseUrl: string, kind: BundleKind): string {
	return `${normalizeBasePrefix(baseUrl)}${rootDirNameFor(kind)}/versions.json`;
}

function buildBundleFileUrl(
	baseUrl: string,
	kind: BundleKind,
	name: string,
	version: string,
	relPath: string,
): string {
	return `${normalizeBasePrefix(baseUrl)}${rootDirNameFor(kind)}/${name}@${version}/${relPath}`;
}

function toCategory(relPath: string): string {
	const slashIdx = relPath.indexOf('/');
	return slashIdx > 0 ? relPath.slice(0, slashIdx) : 'root';
}

function parseMarkdownMeta(markdown: string): BundleAssetMeta {
	const meta: BundleAssetMeta = {};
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

function makeAssetFiles(
	rawEntries: ReadonlyArray<{ relPath: string; content: string }>,
	kind: BundleKind,
	name: string,
	version: string,
	baseUrl: string,
): BundleAssetFile[] {
	return [...rawEntries]
		.sort((a, b) => a.relPath.localeCompare(b.relPath))
		.map(({ relPath, content }) => ({
			path: relPath,
			url: buildBundleFileUrl(baseUrl, kind, name, version, relPath),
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

function readManifestVersions(repoRoot: string, rootDirName: 'styles' | 'addons'): Map<string, string> {
	const result = new Map<string, string>();
	const manifestPath = path.join(repoRoot, '.release-please-manifest.json');
	if (!fs.existsSync(manifestPath)) {
		return result;
	}
	try {
		const parsed = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as Record<string, unknown>;
		const prefix = `${rootDirName}/`;
		for (const [key, value] of Object.entries(parsed)) {
			if (!key.startsWith(prefix) || typeof value !== 'string' || !value.trim()) {
				continue;
			}
			const name = key.slice(prefix.length);
			if (!name || name.includes('/')) continue;
			const bare = stripLeadingV(value);
			if (parseSemver(bare)) {
				result.set(name, bare);
			}
		}
	} catch {
		return result;
	}
	return result;
}

function listBundleTags(repoRoot: string, rootDirName: 'styles' | 'addons', name: string): string[] {
	const prefix = `${rootDirName}/${name}/v`;
	try {
		const out = runGit(repoRoot, ['tag', '-l', `${prefix}*`]);
		return out
			.split('\n')
			.map((line) => line.trim())
			.filter((tag) => tag.startsWith(prefix));
	} catch {
		return [];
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

function maybeFetchMissingBundleTags(
	repoRoot: string,
	rootDirName: 'styles' | 'addons',
	names: string[],
	manifestVersions: Map<string, string>,
	skipGitFetch: boolean,
): void {
	if (skipGitFetch || process.env.EVENTSALSA_SKIP_GIT_FETCH === '1') {
		return;
	}
	const needsFetch = names.some((name) => {
		const existing = listBundleTags(repoRoot, rootDirName, name);
		const manifestVer = manifestVersions.get(name);
		const expectedTag = manifestVer ? `${rootDirName}/${name}/v${manifestVer}` : undefined;
		return (expectedTag && !existing.includes(expectedTag)) || (manifestVer && existing.length === 0);
	});
	if (!needsFetch) {
		return;
	}
	const remote = hasOriginRemote(repoRoot) ? 'origin' : PUBLIC_REPO_REMOTE;
	const refspec = `refs/tags/${rootDirName}/*:refs/tags/${rootDirName}/*`;
	try {
		runGit(repoRoot, ['fetch', '--no-tags', '--depth=1', remote, refspec], GIT_FETCH_TIMEOUT_MS);
	} catch (err) {
		const msg = err instanceof Error ? err.message : String(err);
		console.warn(`bundle-assets: unable to fetch ${rootDirName} tags from ${remote}: ${msg}`);
	}
}

function readBundleDescription(absBundleDir: string): string {
	const cfgPath = path.join(absBundleDir, 'bundle.json');
	if (!fs.existsSync(cfgPath)) {
		return '';
	}
	try {
		const cfg = JSON.parse(fs.readFileSync(cfgPath, 'utf8')) as BundleConfigFile;
		return typeof cfg.description === 'string' ? cfg.description.trim() : '';
	} catch {
		return '';
	}
}

function collectWorkingTreeEntries(absBundleDir: string): Array<{ relPath: string; content: string }> {
	const entries: Array<{ relPath: string; content: string }> = [];
	const walk = (dir: string): void => {
		if (!fs.existsSync(dir)) return;
		const children = fs.readdirSync(dir, { withFileTypes: true });
		children.sort((a, b) => a.name.localeCompare(b.name));
		for (const child of children) {
			const abs = path.join(dir, child.name);
			if (child.isDirectory()) {
				walk(abs);
			} else if (child.isFile() && child.name.endsWith('.md')) {
				const relPath = path.relative(absBundleDir, abs).split(path.sep).join('/');
				entries.push({
					relPath,
					content: fs.readFileSync(abs, 'utf8'),
				});
			}
		}
	};

	walk(path.join(absBundleDir, 'rules'));
	walk(path.join(absBundleDir, 'skills'));
	walk(path.join(absBundleDir, 'workflow'));
	return entries.sort((a, b) => a.relPath.localeCompare(b.relPath));
}

function collectGitTagEntries(
	repoRoot: string,
	tag: string,
	rootDirName: 'styles' | 'addons',
	name: string,
): Array<{ relPath: string; content: string }> {
	const gitPrefix = `${rootDirName}/${name}/`;
	const subtrees = [`${gitPrefix}rules`, `${gitPrefix}skills`, `${gitPrefix}workflow`];
	const treeOut = runGit(repoRoot, ['ls-tree', '-r', '-z', '--name-only', tag, '--', ...subtrees]);
	const paths = treeOut
		.split('\0')
		.map((p) => p.trim())
		.filter((p) => p.startsWith(gitPrefix) && p.endsWith('.md'))
		.sort((a, b) => a.localeCompare(b));

	return paths.map((gitPath) => ({
		relPath: gitPath.slice(gitPrefix.length),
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

export function loadBundleCatalog(
	kind: BundleKind,
	options: LoadBundleCatalogOptions = {},
): BundleCatalog {
	const repoRoot = resolveRepoRoot(options.repoRoot);
	const rootDirName = rootDirNameFor(kind);
	const baseUrl = normalizeBasePrefix(options.baseUrl ?? '/');
	const siteUrl = normalizeSiteUrl(options.siteUrl ?? DEFAULT_SITE_URL);
	const bundlesRoot = path.join(repoRoot, rootDirName);

	if (!fs.existsSync(bundlesRoot)) {
		return { kind, rootDirName, siteUrl, baseUrl, items: [] };
	}

	const names = fs
		.readdirSync(bundlesRoot, { withFileTypes: true })
		.filter((entry) => entry.isDirectory() && fs.existsSync(path.join(bundlesRoot, entry.name, 'bundle.json')))
		.map((entry) => entry.name)
		.sort((a, b) => a.localeCompare(b));

	const manifestVersions = readManifestVersions(repoRoot, rootDirName);
	maybeFetchMissingBundleTags(repoRoot, rootDirName, names, manifestVersions, options.skipGitFetch === true);
	const headIsRelease = isHeadReleaseCommit(repoRoot);

	const items: BundleCatalogItem[] = [];
	for (const name of names) {
		const absBundleDir = path.join(bundlesRoot, name);
		const description = readBundleDescription(absBundleDir);
		const workingEntries = collectWorkingTreeEntries(absBundleDir);
		const tagVersions = new Map<string, { ref: string; entries: Array<{ relPath: string; content: string }> }>();

		const tagPrefix = `${rootDirName}/${name}/`;
		for (const fullTag of listBundleTags(repoRoot, rootDirName, name)) {
			const vTag = fullTag.slice(tagPrefix.length);
			if (!parseSemver(vTag)) continue;
			const bare = stripLeadingV(vTag);
			const entries = collectGitTagEntries(repoRoot, fullTag, rootDirName, name);
			if (entries.length === 0) continue;
			tagVersions.set(bare, { ref: fullTag, entries });
		}

		// During the brief window after a release PR merges before the tag
		// push completes, materialize the declared manifest release from HEAD.
		const manifestVer = manifestVersions.get(name);
		if (manifestVer && !tagVersions.has(manifestVer) && workingEntries.length > 0 && headIsRelease) {
			tagVersions.set(manifestVer, { ref: 'HEAD', entries: workingEntries });
		}

		const sortedBareVersions = Array.from(tagVersions.keys()).sort(compareSemverDesc);
		const latestBareVersion = sortedBareVersions[0] ?? '';

		const makeRelease = (
			version: string,
			resolvedVersion: string,
			ref: string,
			rawEntries: ReadonlyArray<{ relPath: string; content: string }>,
		): BundleAssetRelease => ({
			name,
			version,
			resolvedVersion,
			ref,
			bundleParam: `${name}@${version}`,
			files: makeAssetFiles(rawEntries, kind, name, version, baseUrl),
			llmsTxtUrl: buildBundleFileUrl(baseUrl, kind, name, version, 'llms.txt'),
			indexUrl: buildBundleFileUrl(baseUrl, kind, name, version, 'index.json'),
		});

		const releases: BundleAssetRelease[] = [];
		const latestSource =
			latestBareVersion === ''
				? { ref: 'main', entries: workingEntries }
				: tagVersions.get(latestBareVersion);
		if (latestSource && latestSource.entries.length > 0) {
			releases.push(
				makeRelease(
					'latest',
					latestBareVersion === '' ? 'main' : `v${latestBareVersion}`,
					latestSource.ref,
					latestSource.entries,
				),
			);
		}
		if (workingEntries.length > 0) {
			releases.push(makeRelease('main', 'main', 'main', workingEntries));
		}
		for (const bare of sortedBareVersions) {
			const source = tagVersions.get(bare);
			if (!source) continue;
			const vTag = `v${bare}`;
			releases.push(makeRelease(vTag, vTag, source.ref, source.entries));
		}

		items.push({
			name,
			description,
			latestVersion: latestBareVersion,
			versions: sortedBareVersions,
			releases,
		});
	}

	return {
		kind,
		rootDirName,
		siteUrl,
		baseUrl,
		items,
	};
}

const cachedCatalogs = new Map<BundleKind, BundleCatalog>();

export function getCachedBundleCatalog(kind: BundleKind): BundleCatalog {
	let catalog = cachedCatalogs.get(kind);
	if (!catalog) {
		catalog = loadBundleCatalog(kind);
		cachedCatalogs.set(kind, catalog);
	}
	return catalog;
}

export function renderBundleVersionsJson(catalog: BundleCatalog): string {
	const payload = {
		schema_version: 1,
		kind: catalog.kind,
		items: catalog.items.map((item) => ({
			name: item.name,
			description: item.description,
			latest: item.latestVersion,
			versions: item.versions,
		})),
	};
	return `${JSON.stringify(payload, null, 2)}\n`;
}

export function renderBundleLlmsTxt(
	kind: BundleKind,
	item: BundleCatalogItem,
	release: BundleAssetRelease,
	siteUrl = DEFAULT_SITE_URL,
	baseUrl = '/',
): string {
	const rootDirName = rootDirNameFor(kind);
	const lines: string[] = [
		`# eventsalsa.dev/${rootDirName}/${item.name} (${release.resolvedVersion})`,
		'',
		`> ${item.description || `Raw Markdown files for ${kind} bundle \`${item.name}\`.`} (\`${item.name}@${release.version}\`, resolved to \`${release.resolvedVersion}\`, source \`${release.ref}\`).`,
		'',
		`- Index JSON: ${toAbsoluteUrl(siteUrl, release.indexUrl)}`,
		`- All Versions: ${toAbsoluteUrl(siteUrl, buildBundleVersionsUrl(baseUrl, kind))}`,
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

export function renderBundleIndexJson(
	kind: BundleKind,
	item: BundleCatalogItem,
	release: BundleAssetRelease,
	siteUrl = DEFAULT_SITE_URL,
	baseUrl = '/',
): string {
	const payload = {
		schema_version: 1,
		kind,
		name: item.name,
		description: item.description,
		version: release.version,
		resolvedVersion: release.resolvedVersion,
		ref: release.ref,
		llmsTxtUrl: toAbsoluteUrl(siteUrl, release.llmsTxtUrl),
		versionsUrl: toAbsoluteUrl(siteUrl, buildBundleVersionsUrl(baseUrl, kind)),
		files: release.files.map((file) => ({
			path: file.path,
			url: toAbsoluteUrl(siteUrl, file.url),
			category: file.category,
			bytes: file.bytes,
			sha256: file.sha256,
			...(file.meta.name ? { name: file.meta.name } : {}),
			...(file.meta.summary ? { summary: file.meta.summary } : {}),
			...(file.meta.description ? { description: file.meta.description } : {}),
			...(file.meta.title ? { title: file.meta.title } : {}),
		})),
	};
	return `${JSON.stringify(payload, null, 2)}\n`;
}
