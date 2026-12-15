//! Zed extension adapter launching the pure-stdlib `choreo lsp` language server.

use std::fs;
use zed_extension_api::{self as zed, Result, settings::LspSettings};

const GITHUB_REPO: &str = "eventsalsa/eventsalsa";
const CHOREO_BIN: &str = "choreo";
const INSTALL_HINT: &str = "choreo binary was not found on PATH and no compatible release binary could be downloaded; install it with `go install eventsalsa.dev/choreo/cmd/choreo@latest` (or configure lsp.choreo-lsp.binary.path in Zed settings.json)";

struct ChoreoExtension {
    cached_binary_path: Option<String>,
}

impl zed::Extension for ChoreoExtension {
    fn new() -> Self {
        Self {
            cached_binary_path: None,
        }
    }

    fn language_server_command(
        &mut self,
        language_server_id: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<zed::Command> {
        let lsp_settings = LspSettings::for_worktree(language_server_id.as_ref(), worktree).ok();
        let shell_env = worktree.shell_env();

        let (custom_path, custom_args, custom_env) = match lsp_settings.and_then(|s| s.binary) {
            Some(bin) => (
                bin.path,
                bin.arguments,
                bin.env.map(|m| m.into_iter().collect()),
            ),
            None => (None, None, None),
        };

        let result = self.resolve_command(
            Some(language_server_id),
            custom_path,
            custom_args,
            custom_env,
            &shell_env,
            |cand| worktree.which(cand),
        );

        match result {
            Ok(cmd) => {
                zed::set_language_server_installation_status(
                    language_server_id,
                    &zed::LanguageServerInstallationStatus::None,
                );
                Ok(cmd)
            }
            Err(err) => {
                zed::set_language_server_installation_status(
                    language_server_id,
                    &zed::LanguageServerInstallationStatus::Failed(err.clone()),
                );
                Err(err)
            }
        }
    }

    fn language_server_initialization_options(
        &mut self,
        language_server_id: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<Option<zed::serde_json::Value>> {
        let settings = LspSettings::for_worktree(language_server_id.as_ref(), worktree)?;
        Ok(settings.initialization_options)
    }

    fn language_server_workspace_configuration(
        &mut self,
        language_server_id: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<Option<zed::serde_json::Value>> {
        let settings = LspSettings::for_worktree(language_server_id.as_ref(), worktree)?;
        Ok(settings.settings)
    }
}

impl ChoreoExtension {
    fn resolve_command(
        &mut self,
        language_server_id: Option<&zed::LanguageServerId>,
        custom_path: Option<String>,
        custom_args: Option<Vec<String>>,
        custom_env: Option<Vec<(String, String)>>,
        shell_env: &[(String, String)],
        mut which: impl FnMut(&str) -> Option<String>,
    ) -> Result<zed::Command> {
        let command = if let Some(path) = custom_path.filter(|p| !p.trim().is_empty()) {
            path
        } else if let Some(found) = find_choreo_binary(shell_env, &mut which) {
            found
        } else if let Some(cached) = self
            .cached_binary_path
            .as_ref()
            .filter(|p| is_existing_file(p))
        {
            cached.clone()
        } else if let Some(id) = language_server_id {
            self.download_release_binary(id)?
        } else {
            return Err(INSTALL_HINT.to_string());
        };

        let args = match custom_args {
            Some(a) if !a.is_empty() => a,
            _ => vec!["lsp".to_string()],
        };

        let mut env = shell_env.to_vec();
        if let Some(extra) = custom_env {
            env.extend(extra);
        }

        Ok(zed::Command { command, args, env })
    }

    fn download_release_binary(
        &mut self,
        language_server_id: &zed::LanguageServerId,
    ) -> Result<String> {
        zed::set_language_server_installation_status(
            language_server_id,
            &zed::LanguageServerInstallationStatus::CheckingForUpdate,
        );

        let release = zed::latest_github_release(
            GITHUB_REPO,
            zed::GithubReleaseOptions {
                require_assets: true,
                pre_release: false,
            },
        )
        .map_err(|err| format!("{err}; {INSTALL_HINT}"))?;

        let (os, arch) = zed::current_platform();
        let (asset, file_type, bin_name) = select_release_asset(&release.assets, os, arch)
            .ok_or_else(|| {
                format!(
                    "no matching choreo release asset for {:?}/{:?} in {}; {}",
                    os, arch, release.version, INSTALL_HINT
                )
            })?;

        let version_dir = format!("choreo-{}", sanitize_version(&release.version));
        let bin_path = format!("{version_dir}/{bin_name}");

        if !is_existing_file(&bin_path) {
            zed::set_language_server_installation_status(
                language_server_id,
                &zed::LanguageServerInstallationStatus::Downloading,
            );
            let target_path = match file_type {
                zed::DownloadedFileType::Uncompressed => {
                    let _ = fs::create_dir_all(&version_dir);
                    bin_path.as_str()
                }
                _ => version_dir.as_str(),
            };
            zed::download_file(&asset.download_url, target_path, file_type)
                .map_err(|err| format!("download {}: {err}; {INSTALL_HINT}", asset.name))?;

            if !matches!(os, zed::Os::Windows) {
                zed::make_file_executable(&bin_path)?;
            }
            if !is_existing_file(&bin_path) {
                return Err(format!(
                    "downloaded archive {} did not contain {}; {}",
                    asset.name, bin_path, INSTALL_HINT
                ));
            }
        }

        self.cached_binary_path = Some(bin_path.clone());
        Ok(bin_path)
    }
}

fn find_choreo_binary(
    shell_env: &[(String, String)],
    which: &mut impl FnMut(&str) -> Option<String>,
) -> Option<String> {
    if let Some(path) = which(CHOREO_BIN) {
        return Some(path);
    }
    for candidate in fallback_candidates(shell_env) {
        if let Some(path) = which(&candidate) {
            return Some(path);
        }
    }
    None
}

fn fallback_candidates(shell_env: &[(String, String)]) -> Vec<String> {
    let mut out = Vec::new();
    for (k, v) in shell_env {
        if k == "GOPATH" && !v.trim().is_empty() {
            for entry in v.split(':') {
                if !entry.trim().is_empty() {
                    out.push(format!("{entry}/bin/{CHOREO_BIN}"));
                }
            }
        }
        if k == "HOME" && !v.trim().is_empty() {
            out.push(format!("{v}/go/bin/{CHOREO_BIN}"));
        }
    }
    out
}

fn select_release_asset<'a>(
    assets: &'a [zed::GithubReleaseAsset],
    os: zed::Os,
    arch: zed::Architecture,
) -> Option<(
    &'a zed::GithubReleaseAsset,
    zed::DownloadedFileType,
    &'static str,
)> {
    let os_tokens: &[&str] = match os {
        zed::Os::Mac => &["darwin", "macos", "apple-darwin"],
        zed::Os::Linux => &["linux"],
        zed::Os::Windows => &["windows"],
    };
    let arch_tokens: &[&str] = match arch {
        zed::Architecture::Aarch64 => &["arm64", "aarch64"],
        zed::Architecture::X8664 => &["amd64", "x86_64", "x64"],
        zed::Architecture::X86 => &["386", "x86", "i386"],
    };
    let bin_name = match os {
        zed::Os::Windows => "choreo.exe",
        _ => "choreo",
    };

    for asset in assets {
        let lower = asset.name.to_ascii_lowercase();
        if !lower.contains("choreo") {
            continue;
        }
        if lower.ends_with(".sha256")
            || lower.ends_with(".sig")
            || lower.ends_with(".txt")
            || lower.ends_with(".asc")
            || lower.ends_with(".deb")
            || lower.ends_with(".rpm")
            || lower.ends_with(".apk")
            || lower.ends_with(".pkg")
            || lower.ends_with(".msi")
            || lower.ends_with(".appimage")
        {
            continue;
        }
        let os_match = os_tokens.iter().any(|t| contains_token(&lower, t));
        let arch_match = arch_tokens.iter().any(|t| contains_token(&lower, t));
        if !os_match || !arch_match {
            continue;
        }
        let file_type = if lower.ends_with(".tar.gz") || lower.ends_with(".tgz") {
            zed::DownloadedFileType::GzipTar
        } else if lower.ends_with(".zip") {
            zed::DownloadedFileType::Zip
        } else {
            zed::DownloadedFileType::Uncompressed
        };
        return Some((asset, file_type, bin_name));
    }
    None
}

fn contains_token(haystack: &str, token: &str) -> bool {
    let bytes = haystack.as_bytes();
    let tlen = token.len();
    for (idx, _) in haystack.match_indices(token) {
        let before_ok = idx == 0 || !bytes[idx - 1].is_ascii_alphanumeric();
        let after = idx + tlen;
        let after_ok = after == bytes.len() || !bytes[after].is_ascii_alphanumeric();
        if before_ok && after_ok {
            return true;
        }
    }
    false
}

fn sanitize_version(ver: &str) -> String {
    ver.chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || matches!(c, '.' | '-' | '_') {
                c
            } else {
                '_'
            }
        })
        .collect()
}

fn is_existing_file(path: &str) -> bool {
    fs::metadata(path).is_ok_and(|m| m.is_file())
}

zed::register_extension!(ChoreoExtension);

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn resolves_from_path_with_default_lsp_arg() {
        let mut ext = ChoreoExtension {
            cached_binary_path: None,
        };
        let cmd = ext
            .resolve_command(None, None, None, None, &[], |name| {
                (name == "choreo").then(|| "/usr/local/bin/choreo".to_string())
            })
            .expect("should resolve PATH binary");

        assert_eq!(cmd.command, "/usr/local/bin/choreo");
        assert_eq!(cmd.args, vec!["lsp"]);
    }

    #[test]
    fn falls_back_to_gopath_or_home_go_bin() {
        let mut ext = ChoreoExtension {
            cached_binary_path: None,
        };
        let env = vec![
            ("HOME".to_string(), "/home/dev".to_string()),
            ("GOPATH".to_string(), "/workspace/go".to_string()),
        ];
        let cmd = ext
            .resolve_command(None, None, None, None, &env, |cand| {
                (cand == "/workspace/go/bin/choreo").then(|| cand.to_string())
            })
            .expect("should resolve GOPATH binary");

        assert_eq!(cmd.command, "/workspace/go/bin/choreo");
        assert_eq!(cmd.args, vec!["lsp"]);
    }

    #[test]
    fn respects_custom_binary_override() {
        let mut ext = ChoreoExtension {
            cached_binary_path: None,
        };
        let cmd = ext
            .resolve_command(
                None,
                Some("/opt/choreo".to_string()),
                Some(vec!["lsp".to_string()]),
                Some(vec![("FOO".to_string(), "bar".to_string())]),
                &[],
                |_| None,
            )
            .expect("should use custom path");

        assert_eq!(cmd.command, "/opt/choreo");
        assert_eq!(cmd.args, vec!["lsp"]);
        assert_eq!(cmd.env, vec![("FOO".to_string(), "bar".to_string())]);
    }

    #[test]
    fn selects_goreleaser_assets_across_platforms() {
        let assets = vec![
            zed::GithubReleaseAsset {
                name: "checksums.txt".to_string(),
                download_url: "https://example.com/checksums.txt".to_string(),
            },
            zed::GithubReleaseAsset {
                name: "choreo_0.2.0_linux_amd64.deb".to_string(),
                download_url: "https://example.com/linux-amd64-deb".to_string(),
            },
            zed::GithubReleaseAsset {
                name: "choreo_0.2.0_linux_amd64.tar.gz".to_string(),
                download_url: "https://example.com/linux-amd64".to_string(),
            },
            zed::GithubReleaseAsset {
                name: "choreo_0.2.0_darwin_arm64.tar.gz".to_string(),
                download_url: "https://example.com/darwin-arm64".to_string(),
            },
            zed::GithubReleaseAsset {
                name: "choreo_0.2.0_windows_amd64.zip".to_string(),
                download_url: "https://example.com/win-amd64".to_string(),
            },
        ];

        let (linux, linux_ft, linux_bin) =
            select_release_asset(&assets, zed::Os::Linux, zed::Architecture::X8664)
                .expect("linux/amd64 asset");
        assert_eq!(linux.name, "choreo_0.2.0_linux_amd64.tar.gz");
        assert!(matches!(linux_ft, zed::DownloadedFileType::GzipTar));
        assert_eq!(linux_bin, "choreo");

        let (mac, mac_ft, _) =
            select_release_asset(&assets, zed::Os::Mac, zed::Architecture::Aarch64)
                .expect("darwin/arm64 asset");
        assert_eq!(mac.name, "choreo_0.2.0_darwin_arm64.tar.gz");
        assert!(matches!(mac_ft, zed::DownloadedFileType::GzipTar));

        let (win, win_ft, win_bin) =
            select_release_asset(&assets, zed::Os::Windows, zed::Architecture::X8664)
                .expect("windows/amd64 asset");
        assert_eq!(win.name, "choreo_0.2.0_windows_amd64.zip");
        assert!(matches!(win_ft, zed::DownloadedFileType::Zip));
        assert_eq!(win_bin, "choreo.exe");

        assert!(select_release_asset(&assets, zed::Os::Linux, zed::Architecture::X86).is_none());
    }
}
