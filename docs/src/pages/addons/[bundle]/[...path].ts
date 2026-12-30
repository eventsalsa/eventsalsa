import type { APIRoute } from 'astro';
import {
	getCachedBundleCatalog,
	renderBundleIndexJson,
	renderBundleLlmsTxt,
} from '../../../lib/bundle-assets';

export function getStaticPaths() {
	const catalog = getCachedBundleCatalog('addon');
	const paths: Array<{
		params: { bundle: string; path: string };
		props: { body: string; contentType: string };
	}> = [];

	for (const item of catalog.items) {
		for (const release of item.releases) {
			for (const file of release.files) {
				paths.push({
					params: { bundle: release.bundleParam, path: file.path },
					props: { body: file.content, contentType: 'text/markdown; charset=utf-8' },
				});
			}
			paths.push({
				params: { bundle: release.bundleParam, path: 'llms.txt' },
				props: {
					body: renderBundleLlmsTxt('addon', item, release, catalog.siteUrl, catalog.baseUrl),
					contentType: 'text/plain; charset=utf-8',
				},
			});
			paths.push({
				params: { bundle: release.bundleParam, path: 'index.json' },
				props: {
					body: renderBundleIndexJson('addon', item, release, catalog.siteUrl, catalog.baseUrl),
					contentType: 'application/json; charset=utf-8',
				},
			});
		}
	}

	return paths;
}

export const GET: APIRoute = ({ props }) => {
	return new Response(props.body, {
		status: 200,
		headers: {
			'content-type': props.contentType,
		},
	});
};
