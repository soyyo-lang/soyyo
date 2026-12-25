const vscode = require('vscode');
const { LanguageClient } = require('vscode-languageclient/node');

let client;

async function start() {
  const command = vscode.workspace.getConfiguration('soyyo').get('path');
  client = new LanguageClient('soyyo', 'Soyyo', { command, args: ['lsp'] }, {
    documentSelector: [{ language: 'soyyo' }],
    initializationOptions: { codeLens: true },
    synchronize: { fileEvents: vscode.workspace.createFileSystemWatcher('**/*.soyyo') },
  });
  try {
    await client.start();
  } catch (e) {
    const open = 'Abrir configuração';
    const r = await vscode.window.showErrorMessage(`Não consegui iniciar "${command} lsp". Confira se o soyyo está instalado ou ajuste soyyo.path.`, open);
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
        vscode.window.showWarningMessage('Confie nesta pasta antes de rodar testes: eles podem executar comandos.');
        return;
      }
      await vscode.workspace.saveAll(false);
      const cfg = vscode.workspace.getConfiguration('soyyo');
      const quote = (value) => ({ value, quoting: vscode.ShellQuoting.Strong });
      const args = ['run', quote(file), ...(match ? ['--match', quote(match)] : []), ...cfg.get('runArgs')];
      const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file));
      const task = new vscode.Task({ type: 'soyyo' }, folder ?? vscode.TaskScope.Workspace, 'testes', 'soyyo', new vscode.ShellExecution(quote(cfg.get('path')), args));
      task.presentationOptions = { clear: true, reveal: vscode.TaskRevealKind.Always };
      vscode.tasks.executeTask(task);
    }),
  );
  await start();
};

exports.deactivate = () => client?.stop();
