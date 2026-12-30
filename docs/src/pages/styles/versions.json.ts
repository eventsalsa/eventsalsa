import type { APIRoute } from 'astro';
import { getCachedBundleCatalog, renderBundleVersionsJson } from '../../lib/bundle-assets';

export const GET: APIRoute = () => {
	const catalog = getCachedBundleCatalog('style');
	return new Response(renderBundleVersionsJson(catalog), {
		status: 200,
		headers: {
			'content-type': 'application/json; charset=utf-8',
		},
	});
};
