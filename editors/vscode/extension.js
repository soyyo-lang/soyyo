const vscode = require('vscode');
const { LanguageClient } = require('vscode-languageclient/node');

let client;

async function start() {
  const command = vscode.workspace.getConfiguration('prova').get('path');
  client = new LanguageClient('prova', 'Prova', { command, args: ['lsp'] }, {
    documentSelector: [{ language: 'prova' }],
    initializationOptions: { codeLens: true },
    synchronize: { fileEvents: vscode.workspace.createFileSystemWatcher('**/*.prova') },
  });
  try {
    await client.start();
  } catch (e) {
    const open = 'Abrir configuração';
    const r = await vscode.window.showErrorMessage(`Não consegui iniciar "${command} lsp". Confira se o prova está instalado ou ajuste prova.path.`, open);
    if (r === open) vscode.commands.executeCommand('workbench.action.openSettings', 'prova.path');
  }
}

exports.activate = async (ctx) => {
  ctx.subscriptions.push(
    vscode.commands.registerCommand('prova.restart', async () => {
      try { await client?.stop(); } catch {}
      await start();
    }),
    // ShellExecution com lista de argumentos deixa o VS Code cuidar das aspas em cada shell.
    vscode.commands.registerCommand('prova.run', async (file, match) => {
      if (!vscode.workspace.isTrusted) {
        vscode.window.showWarningMessage('Confie nesta pasta antes de rodar testes: eles podem executar comandos.');
        return;
      }
      await vscode.workspace.saveAll(false);
      const cfg = vscode.workspace.getConfiguration('prova');
      const quote = (value) => ({ value, quoting: vscode.ShellQuoting.Strong });
      const args = ['run', quote(file), ...(match ? ['--match', quote(match)] : []), ...cfg.get('runArgs')];
      const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file));
      const task = new vscode.Task({ type: 'prova' }, folder ?? vscode.TaskScope.Workspace, 'testes', 'prova', new vscode.ShellExecution(quote(cfg.get('path')), args));
      task.presentationOptions = { clear: true, reveal: vscode.TaskRevealKind.Always };
      vscode.tasks.executeTask(task);
    }),
  );
  await start();
};

exports.deactivate = () => client?.stop();
