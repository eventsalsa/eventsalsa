import type { APIRoute } from 'astro';
import { getCachedBundleCatalog, renderBundleVersionsJson } from '../../lib/bundle-assets';

export const GET: APIRoute = () => {
	const catalog = getCachedBundleCatalog('addon');
	return new Response(renderBundleVersionsJson(catalog), {
		status: 200,
		headers: {
			'content-type': 'application/json; charset=utf-8',
		},
	});
};
