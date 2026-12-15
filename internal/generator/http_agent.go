package generator

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// HTTPAgent returns a single-port PHP agent that exposes an interactive PTY
// over the already-open web port. One file plays two roles:
//   - accessed over HTTP: authenticates by token and proxies stdin/stdout
//     chunks to/from the background worker (op=ping/io/resize/close);
//   - started with "--worker": owns the PTY shell and exchanges data with the
//     web endpoint via files under sys_get_temp_dir()/lgs_h_<token>.
//
// The token is embedded at generation time and must be hex.
func HTTPAgent(token string) (code string, sha string, size int) {
	token = strings.TrimSpace(token)
	code = strings.ReplaceAll(httpAgentTemplate, "__LGS_TOKEN__", token)
	code = strings.Replace(code, "__LGS_FILE_HELPERS__", stableFileAgentPHP, 1)
	sum := sha256.Sum256([]byte(code))
	return code, hex.EncodeToString(sum[:]), len(code)
}

const httpAgentTemplate = `<?php
/* Logos HTTP channel agent (tunnel.php style, single web port) */
@error_reporting(0);
@ini_set('display_errors', '0');
$__lgs_token = '__LGS_TOKEN__';
__LGS_FILE_HELPERS__

function lgs_http_state_dir($token) {
    return rtrim(sys_get_temp_dir(), '/\\') . DIRECTORY_SEPARATOR . 'lgs_h_' . substr($token, 0, 16);
}

function lgs_http_pts($root) {
    $parent = array();
    foreach ((array)@glob('/proc/[0-9]*/stat') as $f) {
        $s = @file_get_contents($f);
        if ($s === false || $s === '') { continue; }
        $rp = strrpos($s, ')');
        if ($rp === false) { continue; }
        $rest = explode(' ', trim(substr($s, $rp + 1)));
        if (count($rest) < 2) { continue; }
        $parent[(int)basename(dirname($f))] = (int)$rest[1];
    }
    foreach ($parent as $pid => $ppid) {
        $p = $pid; $depth = 0; $ok = false;
        while ($p > 1 && $depth < 12) {
            if ($p === $root) { $ok = true; break; }
            if (!isset($parent[$p])) { break; }
            $p = $parent[$p]; $depth++;
        }
        if (!$ok) { continue; }
        $t = @readlink('/proc/' . $pid . '/fd/0');
        if (is_string($t) && strpos($t, '/dev/pts/') === 0) { return $t; }
    }
    return '';
}

function lgs_http_worker_run($token, $cols, $rows) {
    $dir = lgs_http_state_dir($token);
    @mkdir($dir, 0700, true);
    @chmod($dir, 0700);
    foreach (array('err', 'stop', 'in', 'out', 'ctl', 'wok', 'pid', 'req') as $f) {
        @unlink($dir . '/' . $f);
    }
    @file_put_contents($dir . '/in', '');
    @file_put_contents($dir . '/out', '');
    @file_put_contents($dir . '/ctl', '');
    @touch($dir . '/req');

    $cols = max(20, min(500, (int)$cols));
    $rows = max(5, min(200, (int)$rows));
    $inner = 'sh';
    if (DIRECTORY_SEPARATOR === '\\') {
        $inner = 'cmd.exe';
    } else {
        $script = trim((string)@shell_exec('command -v script 2>/dev/null'));
        if ($script !== '') {
            $shcmd = 'stty rows ' . $rows . ' cols ' . $cols . ' 2>/dev/null; exec /bin/sh';
            $inner = 'TERM=xterm-256color ' . $script . ' -qc ' . escapeshellarg($shcmd) . ' /dev/null';
        } else {
            $inner = 'TERM=xterm-256color /bin/sh';
        }
    }

    $pipes = array();
    $proc = false;
    $winIO = (DIRECTORY_SEPARATOR === '\\');
    $outFile = '';
    $errFile = '';
    $outOff = 0;
    $errOff = 0;
    if (function_exists('proc_open')) {
        if ($winIO) {
            $base = @tempnam(sys_get_temp_dir(), 'lgs_');
            if ($base !== false) {
                $outFile = $base . '.out';
                $errFile = $base . '.err';
                @unlink($base);
                @file_put_contents($outFile, '');
                @file_put_contents($errFile, '');
                $spec = array(0 => array('pipe', 'r'), 1 => array('file', $outFile, 'a'), 2 => array('file', $errFile, 'a'));
                $proc = @proc_open($inner, $spec, $pipes);
            }
        } else {
            $spec = array(0 => array('pipe', 'r'), 1 => array('pipe', 'w'), 2 => array('pipe', 'w'));
            $proc = @proc_open($inner, $spec, $pipes);
        }
    }
    if (!is_resource($proc)) {
        if ($outFile !== '') { @unlink($outFile); }
        if ($errFile !== '') { @unlink($errFile); }
        @file_put_contents($dir . '/err', 'proc_open failed: shell unavailable');
        return;
    }
    if (isset($pipes[0])) { @stream_set_blocking($pipes[0], true); }
    foreach (array(1, 2) as $idx) {
        if (isset($pipes[$idx]) && is_resource($pipes[$idx])) { @stream_set_blocking($pipes[$idx], false); }
    }

    @file_put_contents($dir . '/pid', (string)getmypid());
    @touch($dir . '/wok');
    $inOff = 0;
    $inBuf = '';
    $ctlOff = 0;
    $ctlBuf = '';
    $lastWok = time();
    $pts = '';
    $resize = function ($c, $r) use (&$pts, $proc) {
        if ($pts === '') {
            $st = @proc_get_status($proc);
            $pid = (is_array($st) && isset($st['pid'])) ? (int)$st['pid'] : 0;
            if ($pid > 0) { $pts = lgs_http_pts($pid); }
        }
        if ($pts === '') { return; }
        $c = max(20, min(500, (int)$c));
        $r = max(5, min(200, (int)$r));
        @shell_exec('stty -F ' . escapeshellarg($pts) . ' rows ' . $r . ' cols ' . $c . ' 2>/dev/null || stty rows ' . $r . ' cols ' . $c . ' < ' . escapeshellarg($pts) . ' 2>/dev/null');
    };

    while (true) {
        $did = false;
        if (@file_exists($dir . '/stop')) { break; }

        clearstatcache(true, $dir . '/in');
        $sz = @filesize($dir . '/in');
        if ($sz !== false && $sz > $inOff) {
            $fh = @fopen($dir . '/in', 'rb');
            if ($fh) {
                @fseek($fh, $inOff);
                $data = @stream_get_contents($fh);
                @fclose($fh);
                if (is_string($data) && $data !== '') {
                    $inOff += strlen($data);
                    $data = $inBuf . $data;
                    $inBuf = '';
                    while ($data !== '') {
                        if ($data[0] === "\x00") {
                            $magicF = "\x00LGSFILE:";
                            $dlen = strlen($data);
                            if ($dlen < strlen($magicF) && strncmp($data, $magicF, $dlen) === 0) { $inBuf = $data; break; }
                            if (strncmp($data, $magicF, strlen($magicF)) === 0) {
                                $nl = strpos($data, "\n");
                                if ($nl === false) { $inBuf = $data; break; }
                                $line = substr($data, strlen($magicF), $nl - strlen($magicF));
                                $data = substr($data, $nl + 1);
                                $sep = strpos($line, ':');
                                if ($sep !== false) {
                                    $fid = substr($line, 0, $sep);
                                    $fresp = lgs_file_handle(substr($line, $sep + 1));
                                    @file_put_contents($dir . '/out', lgs_frame_resp($fid, $fresp), FILE_APPEND | LOCK_EX);
                                }
                                $did = true;
                                continue;
                            }
                            @fwrite($pipes[0], "\x00");
                            $data = substr($data, 1);
                            $did = true;
                            continue;
                        }
                        $nul = strpos($data, "\x00");
                        if ($nul === false) {
                            @fwrite($pipes[0], $data);
                            $data = '';
                        } elseif ($nul > 0) {
                            @fwrite($pipes[0], substr($data, 0, $nul));
                            $data = substr($data, $nul);
                        }
                        $did = true;
                    }
                }
            }
        }

        clearstatcache(true, $dir . '/ctl');
        $csz = @filesize($dir . '/ctl');
        if ($csz !== false && $csz > $ctlOff) {
            $fh = @fopen($dir . '/ctl', 'rb');
            if ($fh) {
                @fseek($fh, $ctlOff);
                $chunk = @stream_get_contents($fh);
                @fclose($fh);
                if (is_string($chunk) && $chunk !== '') {
                    $ctlOff += strlen($chunk);
                    $ctlBuf .= $chunk;
                    while (($nl = strpos($ctlBuf, "\n")) !== false) {
                        $line = substr($ctlBuf, 0, $nl);
                        $ctlBuf = substr($ctlBuf, $nl + 1);
                        $parts = explode(' ', trim($line));
                        if (count($parts) >= 3 && $parts[0] === 'R') {
                            $resize((int)$parts[1], (int)$parts[2]);
                            $did = true;
                        }
                    }
                }
            }
        }

        if ($winIO) {
            $chunk = lgs_read_file_append($outFile, $outOff, 65536);
            if ($chunk !== '') {
                @file_put_contents($dir . '/out', $chunk, FILE_APPEND | LOCK_EX);
                $did = true;
            }
            $errChunk = lgs_read_file_append($errFile, $errOff, 65536);
            if ($errChunk !== '') {
                @file_put_contents($dir . '/out', $errChunk, FILE_APPEND | LOCK_EX);
                $did = true;
            }
        } else {
            foreach (array(1, 2) as $idx) {
                if (!isset($pipes[$idx]) || !is_resource($pipes[$idx])) { continue; }
                $chunk = lgs_read_pipe($pipes[$idx], 65536);
                if ($chunk !== '') {
                    @file_put_contents($dir . '/out', $chunk, FILE_APPEND | LOCK_EX);
                    $did = true;
                }
            }
        }

        $st = @proc_get_status($proc);
        if (!is_array($st) || empty($st['running'])) { break; }
        clearstatcache(true, $dir . '/req');
        if (@file_exists($dir . '/req') && time() - (int)@filemtime($dir . '/req') > 300) { break; }
        if (time() - $lastWok >= 1) {
            @touch($dir . '/wok');
            $lastWok = time();
        }
        if (!$did) { usleep(8000); }
    }

    @proc_terminate($proc);
    foreach ($pipes as $p) { if (is_resource($p)) { @fclose($p); } }
    @proc_close($proc);
    if ($outFile !== '') { @unlink($outFile); }
    if ($errFile !== '') { @unlink($errFile); }
    foreach (array('err', 'stop', 'in', 'out', 'ctl', 'wok', 'pid', 'req') as $f) {
        @unlink($dir . '/' . $f);
    }
    @rmdir($dir);
    return;
}

if (PHP_SAPI !== 'cli') {
    $__given = isset($_SERVER['HTTP_X_LGS_TOKEN']) ? (string)$_SERVER['HTTP_X_LGS_TOKEN'] : '';
    if ($__given === '' && isset($_GET['t'])) { $__given = (string)$_GET['t']; }
    if (!hash_equals($__lgs_token, $__given)) {
        http_response_code(404);
        exit;
    }
    header('Content-Type: application/octet-stream');
    header('Cache-Control: no-store, no-cache, must-revalidate');
    $__dir = lgs_http_state_dir($__lgs_token);
    $__op = isset($_GET['op']) ? (string)$_GET['op'] : '';
    $__errFile = $__dir . '/err';
    $__alive = @is_file($__dir . '/pid') && @is_file($__dir . '/wok') && !@is_file($__errFile) && (time() - (int)@filemtime($__dir . '/wok') <= 6);
    if ($__op === 'ping') {
        if (!$__alive) {
            http_response_code(503);
            header('X-Lgs-Alive: 0');
            echo @is_file($__errFile) ? (string)@file_get_contents($__errFile) : 'worker not running';
            exit;
        }
        header('X-Lgs-Alive: 1');
        echo 'OK';
        exit;
    }
    if (!$__alive) {
        http_response_code(503);
        header('X-Lgs-Alive: 0');
        echo @is_file($__errFile) ? (string)@file_get_contents($__errFile) : 'worker not running';
        exit;
    }
    @touch($__dir . '/req');

    if ($__op === 'io') {
        $__stdin = @file_get_contents('php://input');
        if (is_string($__stdin) && $__stdin !== '') {
            @file_put_contents($__dir . '/in', $__stdin, FILE_APPEND | LOCK_EX);
        }
        $__off = isset($_GET['off']) ? (int)$_GET['off'] : 0;
        if ($__off < 0) { $__off = 0; }
        $__wait = isset($_GET['wait']) ? (int)$_GET['wait'] : 100;
        if ($__wait < 0) { $__wait = 0; }
        if ($__wait > 1000) { $__wait = 1000; }
        $__outFile = $__dir . '/out';
        $__deadline = microtime(true) + ($__wait / 1000.0);
        $__data = '';
        while (true) {
            clearstatcache(true, $__outFile);
            $__sz = @filesize($__outFile);
            if ($__sz !== false && $__sz > $__off) {
                $__fh = @fopen($__outFile, 'rb');
                if ($__fh) {
                    @fseek($__fh, $__off);
                    $__chunk = @stream_get_contents($__fh, 65536);
                    @fclose($__fh);
                    if (is_string($__chunk)) { $__data = $__chunk; }
                }
                break;
            }
            if (microtime(true) >= $__deadline) { break; }
            usleep(8000);
        }
        header('X-Lgs-Offset: ' . ($__off + strlen($__data)));
        header('X-Lgs-Alive: 1');
        echo $__data;
        exit;
    }
    if ($__op === 'resize') {
        $__c = isset($_GET['cols']) ? (int)$_GET['cols'] : 100;
        $__r = isset($_GET['rows']) ? (int)$_GET['rows'] : 30;
        @file_put_contents($__dir . '/ctl', 'R ' . $__c . ' ' . $__r . "\n", FILE_APPEND | LOCK_EX);
        echo 'OK';
        exit;
    }
    if ($__op === 'close') {
        @file_put_contents($__dir . '/stop', '1');
        echo 'OK';
        exit;
    }
    http_response_code(400);
    exit;
}

if (PHP_SAPI === 'cli') {
    if (isset($argv[1]) && $argv[1] === '--worker') {
        $__c = isset($argv[2]) ? (int)$argv[2] : 100;
        $__r = isset($argv[3]) ? (int)$argv[3] : 30;
        lgs_http_worker_run($__lgs_token, $__c, $__r);
        exit(0);
    }
    http_response_code(404);
    exit;
}
`
