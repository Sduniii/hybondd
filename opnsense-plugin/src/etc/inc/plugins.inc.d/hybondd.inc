<?php

/*
 * Copyright (C) 2026 Telekom5GHybrid contributors
 * All rights reserved.
 */

function hybondd_services()
{
    global $config;

    $services = [];

    if (
        isset($config['OPNsense']['Hybondd']['enabled']) &&
        (string)$config['OPNsense']['Hybondd']['enabled'] === '1'
    ) {
        $services[] = [
            'description' => gettext('Telekom 5G Hybrid (hybondd)'),
            'configd' => [
                'restart' => ['hybondd restart'],
                'start' => ['hybondd start'],
                'stop' => ['hybondd stop'],
            ],
            'name' => 'hybondd',
            'pidfile' => '/var/run/hybondd.pid',
        ];
    }

    return $services;
}

function hybondd_xmlrpc_sync()
{
    return [
        [
            'description' => gettext('Telekom 5G Hybrid (hybondd)'),
            'section' => 'OPNsense.Hybondd',
            'id' => 'hybondd',
            'services' => ['hybondd'],
        ],
    ];
}

function hybondd_firewall(\OPNsense\Firewall\Plugin $fw)
{
    global $config;

    $cfg = $config['OPNsense']['Hybondd'] ?? null;
    if (
        empty($cfg) ||
        (string)($cfg['enabled'] ?? '0') !== '1' ||
        (string)($cfg['enable_nptv6'] ?? '0') !== '1' ||
        empty($cfg['nptv6_interfaces'])
    ) {
        return;
    }

    $hybKey = (string)($cfg['hyb_interface'] ?? 'opt13');
    $ifMap = [];
    foreach ($fw->getInterfaceMapping() as $ifName => $ifInfo) {
        $ifMap[$ifName] = $ifInfo;
    }
    if (empty($ifMap[$hybKey]['if'])) {
        return;
    }
    $hybPhysIf = $ifMap[$hybKey]['if'];

    $haapPrefix56 = hybondd_read_haap_prefix56($hybPhysIf);
    if (empty($haapPrefix56)) {
        return;
    }
    $haapBaseBin = hybondd_prefix_base_bin($haapPrefix56, 56);
    if ($haapBaseBin === null) {
        return;
    }

    $srcIntfs = array_filter(array_map('trim', explode(',', (string)$cfg['nptv6_interfaces'])));
    $fallbackIdx = 16;
    foreach ($srcIntfs as $intf) {
        if (empty($ifMap[$intf]['if']) || $intf === $hybKey) {
            continue;
        }
        $physIf = $ifMap[$intf]['if'];
        $srcPrefix64 = hybondd_iface_global_prefix64($physIf, $haapBaseBin);
        if (empty($srcPrefix64)) {
            continue;
        }

        $trackIdRaw = $config['interfaces'][$intf]['track6-prefix-id'] ?? '';
        if ($trackIdRaw !== '' && preg_match('/^[0-9a-fA-F]+$/', (string)$trackIdRaw)) {
            $subnetId = hexdec((string)$trackIdRaw) & 0xff;
        } else {
            $subnetId = $fallbackIdx++ & 0xff;
        }

        $dstBin = $haapBaseBin;
        $dstBin[7] = chr($subnetId);
        $dstPrefix64 = inet_ntop($dstBin) . '/64';

        $fw->registerNptRule(500, [
            'interface' => $hybKey,
            'from' => $srcPrefix64,
            'to' => $dstPrefix64,
            'descr' => sprintf('hybondd dynamic NPTv6 (%s)', $intf),
        ]);
    }
}

function hybondd_read_haap_prefix56($hybPhysIf)
{
    $sock = @stream_socket_client('unix:///var/run/hybondd.sock', $errno, $errstr, 0.5);
    if ($sock !== false) {
        stream_set_timeout($sock, 0, 500000);
        @fwrite($sock, "status\n");
        $raw = @stream_get_contents($sock);
        @fclose($sock);
        if (!empty($raw)) {
            $data = json_decode($raw, true);
            if (!empty($data['assigned_prefix6']) && strpos($data['assigned_prefix6'], '/') !== false) {
                return $data['assigned_prefix6'];
            }
        }
    }

    // Fallback: inspect global IPv6 address on hyb0.
    $fallback64 = hybondd_iface_global_prefix64($hybPhysIf, null);
    if (!empty($fallback64)) {
        $base = hybondd_prefix_base_bin($fallback64, 56);
        if ($base !== null) {
            return inet_ntop($base) . '/56';
        }
    }
    return '';
}

function hybondd_prefix_base_bin($cidr, $prefixBits)
{
    if (strpos($cidr, '/') === false) {
        return null;
    }
    [$ipStr] = explode('/', $cidr, 2);
    $bin = @inet_pton(trim($ipStr));
    if ($bin === false || strlen($bin) !== 16) {
        return null;
    }
    $fullBytes = intdiv($prefixBits, 8);
    for ($i = $fullBytes; $i < 16; $i++) {
        $bin[$i] = "\x00";
    }
    return $bin;
}

function hybondd_iface_global_prefix64($physIf, $excludePrefix56Bin)
{
    $out = [];
    @exec('/sbin/ifconfig ' . escapeshellarg($physIf) . ' inet6 2>/dev/null', $out);
    foreach ($out as $line) {
        if (!preg_match('/^\s*inet6\s+([0-9a-fA-F:]+)(?:%[a-zA-Z0-9._-]+)?\s+prefixlen\s+(\d+)/', $line, $m)) {
            continue;
        }
        $addr = strtolower($m[1]);
        if ($addr === '::1' || strpos($addr, 'fe80:') === 0 || strpos($addr, 'fc') === 0 || strpos($addr, 'fd') === 0) {
            continue;
        }
        $bin = @inet_pton($addr);
        if ($bin === false || strlen($bin) !== 16) {
            continue;
        }
        // Only global unicast (2000::/3).
        if ((ord($bin[0]) & 0xe0) !== 0x20) {
            continue;
        }
        if ($excludePrefix56Bin !== null && substr($bin, 0, 7) === substr($excludePrefix56Bin, 0, 7)) {
            continue;
        }
        for ($i = 8; $i < 16; $i++) {
            $bin[$i] = "\x00";
        }
        return inet_ntop($bin) . '/64';
    }
    return '';
}
