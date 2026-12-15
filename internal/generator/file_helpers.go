package generator

// stableFileAgentPHP is embedded into both the TCP stable agent and the HTTP
// single-port agent. It handles in-band file frames sent by Logos as
// "\x00LGSFILE:<id>:<base64(json)>\n" and returns
// "\x00LGSFRSP:<id>:<base64(json)>\n". The Go side strips response frames from
// the PTY output stream, so file operations never pollute the terminal.
const stableFileAgentPHP = `
function lgs_fenc($arr) {
    $flags = JSON_UNESCAPED_UNICODE;
    if (defined('JSON_INVALID_UTF8_SUBSTITUTE')) { $flags |= JSON_INVALID_UTF8_SUBSTITUTE; }
    $s = @json_encode($arr, $flags);
    if ($s === false) { $s = '{"ok":false,"error":"json encode failed"}'; }
    return $s;
}
function lgs_read_file_append($path, &$off, $max) {
    if ($path === '') { return ''; }
    clearstatcache(true, $path);
    $sz = @filesize($path);
    if ($sz === false || $sz <= $off) { return ''; }
    $fh = @fopen($path, 'rb');
    if (!$fh) { return ''; }
    @fseek($fh, $off);
    $data = @stream_get_contents($fh, $max);
    @fclose($fh);
    if (!is_string($data) || $data === '') { return ''; }
    $off += strlen($data);
    return $data;
}
function lgs_read_pipe($pipe, $len) {
    if (!is_resource($pipe)) { return ''; }
    $meta = @stream_get_meta_data($pipe);
    if (is_array($meta) && !empty($meta['blocked'])) {
        $r = array($pipe); $w = null; $e = null;
        $n = @stream_select($r, $w, $e, 0, 0);
        if ($n === false || $n < 1) { return ''; }
    }
    $out = @fread($pipe, $len);
    return is_string($out) ? $out : '';
}
function lgs_fwrite_all($sock, $data) {
    $len = strlen($data);
    $off = 0;
    while ($off < $len) {
        $n = @fwrite($sock, substr($data, $off, 65536));
        if ($n === false || $n === 0) { return false; }
        $off += $n;
    }
    return true;
}
function lgs_frame_resp($id, $resp) {
    return "\x00LGSFRSP:" . $id . ":" . base64_encode(lgs_fenc($resp)) . "\n";
}
function lgs_fpath($p) {
    $p = (string)$p;
    if ($p === '' || $p === '.' || $p === '~') {
        $cwd = @getcwd();
        return (is_string($cwd) && $cwd !== '') ? $cwd : '.';
    }
    if ($p[0] === '~' && (strlen($p) === 1 || $p[1] === '/' || $p[1] === '\\')) {
        $home = @getenv('HOME');
        if (!$home) { $home = @getenv('USERPROFILE'); }
        if (!$home) { $home = @getenv('HOMEDRIVE') . @getenv('HOMEPATH'); }
        if ($home) { $p = rtrim($home, '/\\') . substr($p, 1); }
    }
    return $p;
}
function lgs_fentry($full, $name) {
    $type = 'file';
    if (@is_link($full)) { $type = 'link'; }
    elseif (@is_dir($full)) { $type = 'dir'; }
    $size = 0;
    if ($type !== 'dir') { $sz = @filesize($full); if ($sz !== false) { $size = (int)$sz; } }
    $perm = '';
    $pm = @fileperms($full);
    if ($pm !== false) { $perm = substr(sprintf('%o', $pm), -4); }
    $mt = @filemtime($full);
    $mod = ($mt === false) ? '' : date('Y-m-d H:i', $mt);
    return array('name' => (string)$name, 'path' => (string)$full, 'type' => $type, 'size' => $size, 'perm' => $perm, 'modTime' => $mod);
}
function lgs_fdel($p) {
    if (@is_link($p) || @is_file($p)) { return @unlink($p); }
    if (@is_dir($p)) {
        $items = @scandir($p);
        if ($items === false) { return false; }
        foreach ($items as $n) {
            if ($n === '.' || $n === '..') { continue; }
            if (!lgs_fdel(rtrim($p, '/\\') . DIRECTORY_SEPARATOR . $n)) { return false; }
        }
        return @rmdir($p);
    }
    return @unlink($p);
}
function lgs_file_handle($b64) {
    $raw = @base64_decode((string)$b64, true);
    if ($raw === false) { return array('ok' => false, 'error' => 'invalid file request'); }
    $req = @json_decode($raw, true);
    if (!is_array($req) || !isset($req['op'])) { return array('ok' => false, 'error' => 'invalid file request'); }
    $op = (string)$req['op'];
    $argPath = isset($req['path']) ? (string)$req['path'] : '';
    if ($op === 'list') {
        $p = lgs_fpath($argPath);
        if (!@is_dir($p)) { return array('ok' => false, 'error' => '目录不存在: ' . $p); }
        $items = @scandir($p);
        if ($items === false) { return array('ok' => false, 'error' => '无法读取目录: ' . $p); }
        $entries = array();
        foreach ($items as $n) {
            if ($n === '.' || $n === '..') { continue; }
            $full = rtrim($p, '/\\') . DIRECTORY_SEPARATOR . $n;
            $entries[] = lgs_fentry($full, $n);
        }
        return array('ok' => true, 'entries' => $entries);
    }
    if ($op === 'read') {
        $p = lgs_fpath($argPath);
        if (@is_dir($p)) { return array('ok' => false, 'error' => '目标是目录: ' . $p); }
        if (!@is_file($p)) { return array('ok' => false, 'error' => '文件不存在: ' . $p); }
        $off = isset($req['offset']) ? (int)$req['offset'] : 0;
        if ($off < 0) { $off = 0; }
        $lim = isset($req['limit']) ? (int)$req['limit'] : 262144;
        if ($lim < 1) { $lim = 262144; }
        if ($lim > 1048576) { $lim = 1048576; }
        $sz = @filesize($p);
        if ($sz === false) { $sz = 0; }
        $fh = @fopen($p, 'rb');
        if (!$fh) { return array('ok' => false, 'error' => '无法打开文件: ' . $p); }
        if ($off > 0) { @fseek($fh, $off); }
        $data = @fread($fh, $lim);
        @fclose($fh);
        if ($data === false) { return array('ok' => false, 'error' => '读取失败: ' . $p); }
        $next = $off + strlen($data);
        $eof = ($next >= $sz) || (strlen($data) === 0);
        return array('ok' => true, 'data' => base64_encode($data), 'offset' => $next, 'size' => (int)$sz, 'eof' => $eof);
    }
    if ($op === 'write') {
        $p = lgs_fpath($argPath);
        if ($p === '') { return array('ok' => false, 'error' => '写入路径为空'); }
        $data = @base64_decode(isset($req['data']) ? (string)$req['data'] : '', true);
        if ($data === false) { return array('ok' => false, 'error' => '写入数据不是合法 base64'); }
        $first = !empty($req['first']);
        $off = isset($req['offset']) ? (int)$req['offset'] : 0;
        if ($off < 0) { $off = 0; }
        $dir = dirname($p);
        if ($dir !== '' && $dir !== '.' && !@is_dir($dir)) { @mkdir($dir, 0777, true); }
        $fh = $first ? @fopen($p, 'wb') : @fopen($p, 'r+b');
        if (!$fh && !$first) { $fh = @fopen($p, 'wb'); }
        if (!$fh) { return array('ok' => false, 'error' => '无法写入文件: ' . $p); }
        if ($off > 0) { @fseek($fh, $off); }
        $n = 0;
        if (strlen($data) > 0) {
            $w = @fwrite($fh, $data);
            if ($w === false) { @fclose($fh); return array('ok' => false, 'error' => '写入失败: ' . $p); }
            $n = (int)$w;
        }
        @fflush($fh);
        @fclose($fh);
        return array('ok' => true, 'written' => $n);
    }
    if ($op === 'delete') {
        $p = lgs_fpath($argPath);
        if (!@file_exists($p) && !@is_link($p)) { return array('ok' => false, 'error' => '路径不存在: ' . $p); }
        if (!lgs_fdel($p)) { return array('ok' => false, 'error' => '删除失败: ' . $p); }
        return array('ok' => true);
    }
    if ($op === 'mkdir') {
        $p = lgs_fpath($argPath);
        if ($p === '') { return array('ok' => false, 'error' => '目录路径为空'); }
        if (@is_dir($p)) { return array('ok' => true); }
        if (!@mkdir($p, 0777, true)) { return array('ok' => false, 'error' => '创建目录失败: ' . $p); }
        return array('ok' => true);
    }
    if ($op === 'rename') {
        $from = lgs_fpath(isset($req['from']) ? (string)$req['from'] : '');
        $to = lgs_fpath(isset($req['to']) ? (string)$req['to'] : '');
        if ($from === '' || $to === '') { return array('ok' => false, 'error' => '路径为空'); }
        if (!@file_exists($from) && !@is_link($from)) { return array('ok' => false, 'error' => '源路径不存在: ' . $from); }
        $dir = dirname($to);
        if ($dir !== '' && $dir !== '.' && !@is_dir($dir)) { @mkdir($dir, 0777, true); }
        if (!@rename($from, $to)) { return array('ok' => false, 'error' => '重命名失败: ' . $from . ' -> ' . $to); }
        return array('ok' => true);
    }
    return array('ok' => false, 'error' => '未知文件操作: ' . $op);
}
`
