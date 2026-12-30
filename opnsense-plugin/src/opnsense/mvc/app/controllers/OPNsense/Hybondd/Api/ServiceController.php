<?php

/*
 * Copyright (C) 2026 Telekom5GHybrid contributors
 * All rights reserved.
 */

namespace OPNsense\Hybondd\Api;

use OPNsense\Base\ApiMutableServiceControllerBase;
use OPNsense\Core\Backend;
use OPNsense\Core\Config;

class ServiceController extends ApiMutableServiceControllerBase
{
    protected static $internalServiceClass = '\OPNsense\Hybondd\Hybondd';
    protected static $internalServiceTemplate = 'OPNsense/Hybondd';
    protected static $internalServiceEnabled = 'enabled';
    protected static $internalServiceName = 'hybondd';

    protected function reconfigureForceRestart()
    {
        return 1;
    }

    public function reconfigureAction()
    {
        $res = parent::reconfigureAction();
        if (isset($res['status']) && $res['status'] === 'ok') {
            $backend = new Backend();
            $backend->configdRun('filter reload');
        }
        return $res;
    }

    public function liveStatusAction()
    {
        $backend = new Backend();
        $raw = trim((string)$backend->configdRun('hybondd jsonstatus'));
        if ($raw === '') {
            return ['running' => false, 'status' => 'stopped'];
        }
        $decoded = json_decode($raw, true);
        if (!is_array($decoded)) {
            return ['running' => false, 'status' => 'stopped', 'raw' => $raw];
        }
        $decoded['running'] = true;
        return $decoded;
    }

    public function receiverAction()
    {
        $backend = new Backend();
        $raw = trim((string)$backend->configdRun('hybondd receiver'));
        $decoded = json_decode($raw, true);
        if (!is_array($decoded)) {
            return ['reachable' => false, 'error' => 'receiver query failed'];
        }
        return $decoded;
    }

    public function setModeAction()
    {
        if (!$this->request->isPost()) {
            return ['ok' => false, 'error' => 'POST required'];
        }
        $mode = trim((string)$this->request->getPost('mode', 'string', ''));
        if (!in_array($mode, ['bonding', '5g-only'], true)) {
            return ['ok' => false, 'error' => 'invalid mode (expected bonding or 5g-only)'];
        }

        $backend = new Backend();
        $raw = trim((string)$backend->configdRun('hybondd setmode ' . escapeshellarg($mode)));
        $decoded = json_decode($raw, true);
        if (!is_array($decoded) || empty($decoded['ok'])) {
            return [
                'ok' => false,
                'error' => is_array($decoded) && !empty($decoded['error']) ? $decoded['error'] : ($raw ?: 'mode switch failed'),
            ];
        }

        $mdl = $this->getModel();
        $mdl->mode = $mode;
        $mdl->serializeToConfig();
        Config::getInstance()->save();
        $backend->configdRun('template reload OPNsense/Hybondd');

        return $decoded;
    }

    public function setUpstreamPolicyAction()
    {
        if (!$this->request->isPost()) {
            return ['ok' => false, 'error' => 'POST required'];
        }
        $policy = trim((string)$this->request->getPost('upstream_policy', 'string', ''));
        if (!in_array($policy, ['dsl-first', '5g-first'], true)) {
            return ['ok' => false, 'error' => 'invalid upstream_policy (expected dsl-first or 5g-first)'];
        }

        $backend = new Backend();
        $raw = trim((string)$backend->configdRun('hybondd setupstreampolicy ' . escapeshellarg($policy)));
        $decoded = json_decode($raw, true);
        if (!is_array($decoded) || empty($decoded['ok'])) {
            return [
                'ok' => false,
                'error' => is_array($decoded) && !empty($decoded['error']) ? $decoded['error'] : ($raw ?: 'upstream policy switch failed'),
            ];
        }

        $mdl = $this->getModel();
        $mdl->upstream_policy = $policy;
        $mdl->serializeToConfig();
        Config::getInstance()->save();
        $backend->configdRun('template reload OPNsense/Hybondd');

        return $decoded;
    }

    public function logsAction()
    {
        $lines = [];
        @exec("grep -i 'hybondd' /var/log/system/latest.log 2>/dev/null | tail -n 80", $lines);
        return ['lines' => $lines];
    }
}
