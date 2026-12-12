# Use .NET pipes rather than PowerShell's native stderr-to-ErrorRecord adapter.
# Both streams are drained concurrently with bounded capture and a deadline.
function Initialize-ReleaseCommandRunner {
    if ('CodexAutoRetry.ReleaseCommand' -as [type]) { return }
    Add-Type -TypeDefinition @'
using System;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading.Tasks;
namespace CodexAutoRetry {
    public sealed class CommandResult {
        public int ExitCode = -1;
        public string Output = "";
        public string ErrorOutput = "";
        public string Failure = "";
    }
    public static class ReleaseCommand {
        private sealed class Capture { public string Text; public bool Truncated; }
        private static async Task<Capture> Read(StreamReader reader, int limit, bool keepTail) {
            var buffer = new char[4096];
            var text = new StringBuilder();
            bool truncated = false;
            int n;
            while ((n = await reader.ReadAsync(buffer, 0, buffer.Length).ConfigureAwait(false)) > 0) {
                int overflow = Math.Max(0, text.Length + n - limit);
                if (keepTail && overflow > 0) text.Remove(0, overflow);
                int keep = Math.Min(n, limit - text.Length);
                text.Append(buffer, 0, keep);
                truncated |= overflow > 0;
            }
            return new Capture { Text = text.ToString(), Truncated = truncated };
        }
        private static string Quote(string value) {
            var text = new StringBuilder("\"");
            int slashes = 0;
            foreach (char ch in value) {
                if (ch == '\\') { slashes++; continue; }
                if (ch == '"') { text.Append('\\', slashes * 2 + 1); text.Append(ch); }
                else { text.Append('\\', slashes); text.Append(ch); }
                slashes = 0;
            }
            text.Append('\\', slashes * 2); text.Append('"');
            return text.ToString();
        }
        public static CommandResult Run(string path, string[] args, int timeout, bool windowsPowerShellInstaller) {
            var result = new CommandResult();
            using (var process = new Process()) {
                bool started = false;
                process.StartInfo.FileName = path;
                process.StartInfo.Arguments = String.Join(" ", Array.ConvertAll(args, Quote));
                process.StartInfo.UseShellExecute = false;
                process.StartInfo.CreateNoWindow = true;
                process.StartInfo.RedirectStandardOutput = true;
                process.StartInfo.RedirectStandardError = true;
                try {
                    Encoding encoding = new UTF8Encoding(false);
                    if (windowsPowerShellInstaller) {
                        // Match native PowerShell invocation: 5.1 rebuilds its module path at startup.
                        process.StartInfo.EnvironmentVariables.Remove("PSModulePath");
                        encoding = Encoding.GetEncoding(System.Globalization.CultureInfo.CurrentCulture.TextInfo.OEMCodePage);
                    }
                    process.StartInfo.StandardOutputEncoding = encoding;
                    process.StartInfo.StandardErrorEncoding = encoding;
                    process.Start();
                    started = true;
                    var stdout = Read(process.StandardOutput, windowsPowerShellInstaller ? 32768 : 4 * 1024 * 1024, windowsPowerShellInstaller);
                    var stderr = Read(process.StandardError, 32768, windowsPowerShellInstaller);
                    if (!process.WaitForExit(timeout)) {
                        result.Failure = "timeout";
                        // This handle belongs only to the diagnostic/install child.
                        process.Kill();
                        process.WaitForExit(5000);
                    }
                    if (process.HasExited) result.ExitCode = process.ExitCode;
                    if (!Task.WaitAll(new Task[] { stdout, stderr }, 5000)) {
                        result.Failure = "output_timeout";
                    }
                    if (stdout.Status == TaskStatus.RanToCompletion) {
                        result.Output = stdout.Result.Text;
                        if (!windowsPowerShellInstaller && stdout.Result.Truncated) result.Failure = "output_limit";
                    }
                    if (stderr.Status == TaskStatus.RanToCompletion) result.ErrorOutput = stderr.Result.Text;
                } catch {
                    if (result.Failure == "") result.Failure = "process_io";
                } finally {
                    // Do not leave our child running after a pipe/setup failure.
                    // Never enumerate or signal any caller/host process here.
                    if (started) {
                        try {
                            if (!process.HasExited) {
                                process.Kill();
                                if (!process.WaitForExit(5000)) result.Failure = "cleanup_failed";
                            }
                        } catch { result.Failure = "cleanup_failed"; }
                    }
                }
                if (result.Failure != "") result.ExitCode = -1;
            }
            return result;
        }
    }
}
'@
}

function Get-ReleaseCommandFailure {
    param($Result)
    if ($Result.Failure) { return [string]$Result.Failure }
    # Never print raw stderr: it may contain environment values or tokens.
    if ($Result.ErrorOutput -match '(?i)unexpected argument|unrecognized (option|command)|unknown (option|command)') { return 'unsupported_cli_option' }
    if ($Result.ErrorOutput -match '(?i)timed out|timeout|connection|dns|network') { return 'connection_failure' }
    if ($Result.ErrorOutput -match '(?i)permission denied|access.*denied') { return 'access_denied' }
    if ($Result.ErrorOutput -match '(?i)config|toml|manifest|json') { return 'configuration_error' }
    if ($Result.ExitCode -ne 0) { return 'cli_exit_failure' }
    return 'none'
}
