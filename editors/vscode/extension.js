const vscode = require('vscode');
const { LanguageClient } = require('vscode-languageclient/node');

let client;

// O terminal usa o mesmo idioma do editor, a menos que SOYYO_LANG diga outra coisa.
function language(cfg) {
  const lang = cfg.get('language');
  if (lang !== 'auto') return ['--lang', lang];
  return !process.env.SOYYO_LANG && vscode.env.language.toLowerCase().startsWith('pt') ? ['--lang', 'pt-BR'] : [];
}

// soyyo.path é um caminho ou um comando inteiro, como ["mise", "exec", "--", "soyyo"].
function program(cfg) {
  const [command = 'soyyo', ...args] = [cfg.get('path')].flat().filter(Boolean);
  return { command, args };
}

async function start() {
  const { command, args } = program(vscode.workspace.getConfiguration('soyyo'));
  const lang = vscode.workspace.getConfiguration('soyyo').get('language');
  client = new LanguageClient('soyyo', 'Soyyo', { command, args: [...args, 'lsp', ...(lang === 'auto' ? [] : ['--lang', lang])] }, {
    documentSelector: [{ language: 'soyyo' }],
    initializationOptions: { codeLens: true },
    synchronize: { fileEvents: vscode.workspace.createFileSystemWatcher('**/*.{soyyo,json,yaml,yml}') },
  });
  try {
    await client.start();
  } catch (e) {
    const open = vscode.l10n.t("Open settings");
    const r = await vscode.window.showErrorMessage(vscode.l10n.t("Couldn't start \"{0} lsp\". Check that soyyo is installed, or change soyyo.path.", [command, ...args].join(' ')), open);
    if (r === open) vscode.commands.executeCommand('workbench.action.openSettings', 'soyyo.path');
  }
}

exports.activate = async (ctx) => {
  ctx.subscriptions.push(
    vscode.commands.registerCommand('soyyo.restart', async () => {
      try { await client?.stop(); } catch {}
      await start();
    }),
    // ShellExecution com lista de argumentos deixa o VS Code cuidar das aspas em cada shell.
    vscode.commands.registerCommand('soyyo.run', async (file, match) => {
      if (!vscode.workspace.isTrusted) {
        vscode.window.showWarningMessage(vscode.l10n.t("Trust this folder before running tests: they can run commands."));
        return;
      }
      await vscode.workspace.saveAll(false);
      const cfg = vscode.workspace.getConfiguration('soyyo');
      const quote = (value) => ({ value, quoting: vscode.ShellQuoting.Strong });
      const { command, args: before } = program(cfg);
      const args = [...before.map(quote), 'run', quote(file), ...(match ? ['--match', quote(match)] : []), ...language(cfg), ...cfg.get('runArgs')];
      const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file));
      const task = new vscode.Task({ type: 'soyyo' }, folder ?? vscode.TaskScope.Workspace, 'tests', 'soyyo', new vscode.ShellExecution(quote(command), args));
      task.presentationOptions = { clear: true, reveal: vscode.TaskRevealKind.Always };
      vscode.tasks.executeTask(task);
    }),
  );
  await start();
};

exports.deactivate = () => client?.stop();
