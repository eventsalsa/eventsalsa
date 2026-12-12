//! Zed extension adapter launching the pure-stdlib `choreo lsp` language server.

use zed_extension_api::{self as zed, Result, settings::LspSettings};

const CHOREO_BIN: &str = "choreo";
const INSTALL_HINT: &str = "choreo binary was not found on PATH; install it with `go install eventsalsa.dev/choreo/cmd/choreo@latest` (or configure lsp.choreo-lsp.binary.path in Zed settings.json)";

struct ChoreoExtension;

impl zed::Extension for ChoreoExtension {
    fn new() -> Self {
        Self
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

        let result = resolve_command(custom_path, custom_args, custom_env, &shell_env, |cand| {
            worktree.which(cand)
        });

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

fn resolve_command(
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

zed::register_extension!(ChoreoExtension);

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn resolves_from_path_with_default_lsp_arg() {
        let cmd = resolve_command(None, None, None, &[], |name| {
            (name == "choreo").then(|| "/usr/local/bin/choreo".to_string())
        })
        .expect("should resolve PATH binary");

        assert_eq!(cmd.command, "/usr/local/bin/choreo");
        assert_eq!(cmd.args, vec!["lsp"]);
    }

    #[test]
    fn falls_back_to_gopath_or_home_go_bin() {
        let env = vec![
            ("HOME".to_string(), "/home/dev".to_string()),
            ("GOPATH".to_string(), "/workspace/go".to_string()),
        ];
        let cmd = resolve_command(None, None, None, &env, |cand| {
            (cand == "/workspace/go/bin/choreo").then(|| cand.to_string())
        })
        .expect("should resolve GOPATH binary");

        assert_eq!(cmd.command, "/workspace/go/bin/choreo");
        assert_eq!(cmd.args, vec!["lsp"]);
    }

    #[test]
    fn respects_custom_binary_override() {
        let cmd = resolve_command(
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
    fn missing_binary_returns_install_hint() {
        let err = resolve_command(None, None, None, &[], |_| None).unwrap_err();
        assert!(err.contains("eventsalsa.dev/choreo/cmd/choreo@latest"));
    }
}
