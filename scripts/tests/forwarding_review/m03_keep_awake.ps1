param([string]$ScriptPath)
$ErrorActionPreference='Stop'
Add-Type -TypeDefinition @"
using System;
using System.Diagnostics;
using System.ComponentModel;
using System.Runtime.InteropServices;
public static class NyanpassReviewAwake {
 [DllImport("kernel32.dll", SetLastError=true)] static extern uint SetThreadExecutionState(uint flags);
 public static int Run(string executable, string script) {
  if(SetThreadExecutionState(0x80000001)==0) throw new Win32Exception(Marshal.GetLastWin32Error());
  try {
   Console.WriteLine("Temporary system-awake request acquired for the active review process.");
   var info=new ProcessStartInfo(executable,"\""+script+"\"");
   info.UseShellExecute=false;info.CreateNoWindow=true;info.WindowStyle=ProcessWindowStyle.Hidden;info.RedirectStandardOutput=true;info.RedirectStandardError=true;
   using(var process=new Process()){process.StartInfo=info;process.OutputDataReceived+=(sender,e)=>{if(e.Data!=null)Console.WriteLine(e.Data);};process.ErrorDataReceived+=(sender,e)=>{if(e.Data!=null)Console.Error.WriteLine(e.Data);};process.Start();process.BeginOutputReadLine();process.BeginErrorReadLine();process.WaitForExit();return process.ExitCode;}
  } finally {SetThreadExecutionState(0x80000000);Console.WriteLine("Temporary system-awake request released.");}
 }
}
"@
$nodePath=(Get-Command node -ErrorAction Stop).Source
exit [NyanpassReviewAwake]::Run($nodePath,(Resolve-Path -LiteralPath $ScriptPath).Path)
