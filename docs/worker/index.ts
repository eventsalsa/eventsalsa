const GO_IMPORT_CONTENT = 'eventsalsa.dev git https://github.com/eventsalsa/eventsalsa';
const GO_SOURCE_CONTENT =
	'eventsalsa.dev https://github.com/eventsalsa/eventsalsa https://github.com/eventsalsa/eventsalsa/tree/main{/dir} https://github.com/eventsalsa/eventsalsa/blob/main{/dir}/{file}#L{line}';

export interface AssetsFetcher {
	fetch(input: Request | string, init?: RequestInit): Promise<Response>;
}

export interface Env {
	ASSETS: AssetsFetcher;
}

function escapeHtml(value: string): string {
	return value
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;')
		.replace(/"/g, '&quot;')
		.replace(/'/g, '&#39;');
}

function assetContentType(pathname: string): string | null {
	const kitMatch = pathname.match(/^\/kit(?:@|%40)([^/]+)\/(.+)$/);
	const bundleMatch = pathname.match(/^\/(?:styles|addons)\/[^/@]+(?:@|%40)([^/]+)\/(.+)$/);
	const match = kitMatch ?? bundleMatch;
	if (match) {
		const [, , relPath] = match;
		if (relPath.endsWith('.md')) {
			return 'text/markdown; charset=utf-8';
		}
		if (relPath === 'llms.txt') {
			return 'text/plain; charset=utf-8';
		}
		if (relPath === 'index.json') {
			return 'application/json; charset=utf-8';
		}
		return null;
	}
	if (
		pathname === '/kit/versions.json' ||
		pathname === '/styles/versions.json' ||
		pathname === '/addons/versions.json'
	) {
		return 'application/json; charset=utf-8';
	}
	return null;
}

function assetCacheControl(pathname: string): string {
	if (
		pathname === '/kit/versions.json' ||
		pathname === '/styles/versions.json' ||
		pathname === '/addons/versions.json' ||
		/^\/kit(?:@|%40)(?:latest|main)\//.test(pathname) ||
		/^\/(?:styles|addons)\/[^/@]+(?:@|%40)(?:latest|main)\//.test(pathname)
	) {
		return 'public, max-age=300';
	}
	return 'public, max-age=3600';
}

function resolveEncodedAssetRedirect(
	requestUrl: URL,
	assetResponse: Response,
): string | null {
	if (assetResponse.status < 300 || assetResponse.status >= 400) {
		return null;
	}
	const location = assetResponse.headers.get('location');
	if (!location) {
		return null;
	}
	const targetUrl = new URL(location, requestUrl);
	if (targetUrl.origin !== requestUrl.origin) {
		return null;
	}
	try {
		if (decodeURIComponent(targetUrl.pathname) !== decodeURIComponent(requestUrl.pathname)) {
			return null;
		}
	} catch {
		return null;
	}
	return targetUrl.toString();
}

export default {
	async fetch(request: Request, env: Env): Promise<Response> {
		if (request.method === 'GET' || request.method === 'HEAD') {
			const url = new URL(request.url);
			if (url.searchParams.get('go-get') === '1') {
				const cleanPath = url.pathname.replace(/\/+$/, '');
				const pkgPath = `eventsalsa.dev${cleanPath}`;
				const escapedPkg = escapeHtml(pkgPath);
				const pkgDocUrl = `https://pkg.go.dev/${escapedPkg}`;
				const body = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="go-import" content="${GO_IMPORT_CONTENT}" />
<meta name="go-source" content="${GO_SOURCE_CONTENT}" />
<meta http-equiv="refresh" content="0; url=${pkgDocUrl}" />
<title>${escapedPkg}</title>
</head>
<body>
Nothing to see here; <a href="${pkgDocUrl}">see the Go package documentation for ${escapedPkg}</a>.
</body>
</html>
`;

				return new Response(request.method === 'HEAD' ? null : body, {
					status: 200,
					headers: {
						'content-type': 'text/html; charset=utf-8',
						'cache-control': 'public, max-age=300',
					},
				});
			}

			let assetResponse = await env.ASSETS.fetch(request);
			const contentType = assetContentType(url.pathname);
			if (contentType) {
				const normalizedUrl = resolveEncodedAssetRedirect(url, assetResponse);
				if (normalizedUrl) {
					void assetResponse.body?.cancel();
					assetResponse = await env.ASSETS.fetch(new Request(normalizedUrl, request));
				}
			}
			if (contentType && assetResponse.ok) {
				const headers = new Headers(assetResponse.headers);
				headers.set('content-type', contentType);
				headers.set('cache-control', assetCacheControl(url.pathname));
				headers.set('access-control-allow-origin', '*');
				return new Response(request.method === 'HEAD' ? null : assetResponse.body, {
					status: assetResponse.status,
					statusText: assetResponse.statusText,
					headers,
				});
			}

			return assetResponse;
		}

		return env.ASSETS.fetch(request);
	},
};
