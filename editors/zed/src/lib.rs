use zed_extension_api::{self as zed, settings::LspSettings, LanguageServerId, Result};

struct Prova;

impl zed::Extension for Prova {
    fn new() -> Self {
        Prova
    }

    /// Usa `lsp.prova.binary` das configurações; sem isso, o `prova` do PATH do projeto (inclusive via mise).
    fn language_server_command(
        &mut self,
        id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<zed::Command> {
        let binary = LspSettings::for_worktree(id.as_ref(), worktree)
            .ok()
            .and_then(|s| s.binary);
        let (path, args) = binary.map(|b| (b.path, b.arguments)).unwrap_or_default();
        let command = path.or_else(|| worktree.which("prova")).ok_or(
            "não encontrei o executável `prova`: coloque-o no PATH ou configure lsp.prova.binary.path",
        )?;
        Ok(zed::Command {
            command,
            args: args.unwrap_or_else(|| vec!["lsp".into()]),
            env: worktree.shell_env(),
        })
    }
}

zed::register_extension!(Prova);
