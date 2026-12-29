<?php
// SPDX-License-Identifier: Apache-2.0

/**
 * Innkeeper for WHMCS: sell in WHMCS what runs on your Innkeeper.
 *
 * WHMCS calls the functions below; see https://developers.whmcs.com/provisioning-modules/. All of
 * them speak with the interface for programs of Innkeeper, below /api/v1/elsewhere. The number of
 * the service in WHMCS is its name there, so nothing has to be kept here. Asked twice, Innkeeper
 * does things once.
 *
 * It is written for PHP 7.4 and later, and needs PHP's cURL, as WHMCS does.
 */

if (!defined('WHMCS')) {
    die('This file is a part of WHMCS and does nothing by itself.');
}

const INNKEEPER_MODULE_VERSION = '0.0.0';

/** What went wrong, as a sentence for the staff. Its code is that of the HTTP answer, or 0. */
class InnkeeperProblem extends Exception
{
}

function innkeeper_MetaData()
{
    return array(
        'DisplayName' => 'Innkeeper',
        'APIVersion' => '1.1',
        'RequiresServer' => true,
        'DefaultSSLPort' => '443',
        'ServiceSingleSignOnLabel' => 'Open the panel',
        'ListAccountsUniqueIdentifierDisplayName' => 'Domain',
        'ListAccountsUniqueIdentifierField' => 'domain',
        'ListAccountsProductField' => 'configoption1',
    );
}

function innkeeper_ConfigOptions()
{
    return array(
        'Plan' => array(
            'Type' => 'text',
            'Size' => '30',
            'Default' => '',
            'Description' => 'The name of a plan in Innkeeper, as the console has it under Plans',
        ),
    );
}

/**
 * Asks Innkeeper, and returns its answer as an array. It always speaks HTTPS and checks the
 * certificate, whatever is ticked for the server: the key could end all that is sold here.
 */
function innkeeper_ask(array $params, $doing, $verb, $path, ?array $body = null)
{
    $host = trim((string) ($params['serverhostname'] ?? ''));
    if ($host === '') {
        $host = trim((string) ($params['serverip'] ?? ''));
    }
    $key = trim((string) ($params['serveraccesshash'] ?? ''));
    if ($key === '') {
        $key = trim((string) ($params['serverpassword'] ?? ''));
    }
    if (!preg_match('/^[A-Za-z0-9.-]+$/', $host)) {
        throw new InnkeeperProblem('Enter the address of your panel as the hostname of the server in WHMCS, such as panel.example.com, without https://');
    }
    if (!preg_match('/^ikp_[A-Za-z0-9_-]+$/', $key)) {
        throw new InnkeeperProblem('Enter the key of the program as the access hash of the server in WHMCS. It begins with ikp_, and the console shows it once, under Programs');
    }
    $port = (int) ($params['serverport'] ?? 0);
    $url = 'https://' . $host . ($port > 0 && $port !== 443 ? ':' . $port : '') . '/api/v1' . $path;
    $sent = $body === null ? null : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE);
    $headers = array('Authorization: Bearer ' . $key, 'Accept: application/json');
    if ($sent !== null) {
        $headers[] = 'Content-Type: application/json';
    }
    $curl = curl_init($url);
    curl_setopt_array($curl, array(
        CURLOPT_CUSTOMREQUEST => $verb,
        CURLOPT_HTTPHEADER => $headers,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_PROTOCOLS => CURLPROTO_HTTPS,
        CURLOPT_SSL_VERIFYPEER => true,
        CURLOPT_SSL_VERIFYHOST => 2,
        CURLOPT_CONNECTTIMEOUT => 10,
        CURLOPT_TIMEOUT => 60,
        CURLOPT_USERAGENT => 'innkeeper-whmcs/' . INNKEEPER_MODULE_VERSION,
    ));
    if ($sent !== null) {
        curl_setopt($curl, CURLOPT_POSTFIELDS, $sent);
    }
    $answer = curl_exec($curl);
    $status = (int) curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    $trouble = curl_error($curl);
    unset($curl);
    $read = is_string($answer) ? json_decode($answer, true) : null;

    // The log of modules is read by many. The key is not in what was sent, and is masked besides. A
    // link that lets somebody in is left out.
    $said = is_string($answer) ? $answer : $trouble;
    if (is_array($read) && isset($read['url'])) {
        $said = 'a link that lets the client in';
    }
    logModuleCall('innkeeper', $doing, $verb . ' ' . $url . ($sent === null ? '' : "\n" . $sent), $status . ' ' . $said, '', array($key));

    if (!is_string($answer)) {
        throw new InnkeeperProblem('Innkeeper at ' . $host . ' does not answer: ' . $trouble);
    }
    if ($status < 200 || $status > 299 || !is_array($read)) {
        $why = is_array($read) && isset($read['message']) && is_string($read['message']) ? $read['message'] : 'it answered ' . $status . ', and not as Innkeeper does. Look at the hostname of the server';
        throw new InnkeeperProblem('Innkeeper says: ' . $why, $status);
    }
    return $read;
}

/** The path of a service: its number in WHMCS is its name in Innkeeper. */
function innkeeper_path(array $params, $what = '')
{
    return '/elsewhere/services/' . (int) $params['serviceid'] . $what;
}

/** How Innkeeper finds a project that came to it before WHMCS sold it there. */
function innkeeper_known(array $params)
{
    return array('userName' => (string) ($params['username'] ?? ''), 'domain' => (string) ($params['domain'] ?? ''));
}

function innkeeper_client(array $params)
{
    $c = isset($params['clientsdetails']) && is_array($params['clientsdetails']) ? $params['clientsdetails'] : array();
    $name = trim((string) ($c['companyname'] ?? ''));
    if ($name === '') {
        $name = trim(($c['firstname'] ?? '') . ' ' . ($c['lastname'] ?? ''));
    }
    return array(
        // What WHMCS keeps for the web can have entities, such as &amp;.
        'number' => (string) (int) $params['userid'],
        'name' => html_entity_decode($name, ENT_QUOTES, 'UTF-8'),
        'email' => trim((string) ($c['email'] ?? '')),
    );
}

/** Runs what WHMCS asked for, and answers as it wants: "success", or what is wrong. */
function innkeeper_do(callable $what)
{
    try {
        $wrong = $what();
        return is_string($wrong) && $wrong !== '' ? $wrong : 'success';
    } catch (Throwable $e) {
        return $e->getMessage();
    }
}

/** Makes the project, or sees to it that it is as it was sold. */
function innkeeper_provide(array $params, $doing)
{
    $plan = trim((string) ($params['configoption1'] ?? ''));
    if ($plan === '') {
        throw new InnkeeperProblem('Enter the plan in the module settings of this product in WHMCS');
    }
    $answer = innkeeper_ask($params, $doing, 'PUT', innkeeper_path($params), innkeeper_known($params) + array(
        'client' => innkeeper_client($params),
        'plan' => html_entity_decode($plan, ENT_QUOTES, 'UTF-8'),
    ));
    $name = (string) ($answer['service']['projectName'] ?? '');
    // WHMCS made up a user name before it asked. The project's own one is shown from now on.
    if ($name !== '' && $name !== (string) ($params['username'] ?? '') && isset($params['model']) && is_object($params['model'])) {
        $params['model']->serviceProperties->save(array('Username' => $name));
    }
}

function innkeeper_CreateAccount(array $params)
{
    return innkeeper_do(function () use ($params) {
        innkeeper_provide($params, 'CreateAccount');
    });
}

function innkeeper_ChangePackage(array $params)
{
    return innkeeper_do(function () use ($params) {
        innkeeper_provide($params, 'ChangePackage');
    });
}

function innkeeper_SuspendAccount(array $params)
{
    return innkeeper_do(function () use ($params) {
        innkeeper_ask($params, 'SuspendAccount', 'POST', innkeeper_path($params, '/suspend'), array(
            'known' => innkeeper_known($params),
            // The documentation does not name it. Without it, the client reads that the host did it.
            'reason' => html_entity_decode((string) ($params['suspendreason'] ?? ''), ENT_QUOTES, 'UTF-8'),
        ));
    });
}

function innkeeper_UnsuspendAccount(array $params)
{
    return innkeeper_do(function () use ($params) {
        $answer = innkeeper_ask($params, 'UnsuspendAccount', 'POST', innkeeper_path($params, '/resume'), array('known' => innkeeper_known($params)));
        $still = (string) ($answer['stillSuspended'] ?? '');
        return $still === '' ? '' : 'WHMCS does not hold it back any more. It stays suspended in Innkeeper for another reason: ' . $still;
    });
}

function innkeeper_TerminateAccount(array $params)
{
    return innkeeper_do(function () use ($params) {
        innkeeper_ask($params, 'TerminateAccount', 'POST', innkeeper_path($params, '/end'), array('known' => innkeeper_known($params)));
    });
}

function innkeeper_TestConnection(array $params)
{
    try {
        innkeeper_ask($params, 'TestConnection', 'GET', '/elsewhere/services');
        return array('success' => true, 'error' => '');
    } catch (Throwable $e) {
        return array('success' => false, 'error' => $e->getMessage());
    }
}

/**
 * Opens the panel for the client. If Innkeeper does not let them in that way, because the key may
 * not or because they have more there than what is sold here, they sign in there with their passkey.
 */
function innkeeper_ServiceSingleSignOn(array $params)
{
    try {
        $answer = innkeeper_ask($params, 'ServiceSingleSignOn', 'POST', innkeeper_path($params, '/let-in'), array(
            'known' => innkeeper_known($params),
            'client' => innkeeper_client($params),
        ));
        return array('success' => true, 'redirectTo' => (string) $answer['url']);
    } catch (InnkeeperProblem $e) {
        if ($e->getCode() === 403) {
            $port = (int) ($params['serverport'] ?? 0);
            return array('success' => true, 'redirectTo' => 'https://' . trim($params['serverhostname']) . ($port > 0 && $port !== 443 ? ':' . $port : '') . '/sign-in');
        }
        return array('success' => false, 'errorMsg' => $e->getMessage());
    } catch (Throwable $e) {
        return array('success' => false, 'errorMsg' => $e->getMessage());
    }
}

function innkeeper_service(array $params, $doing)
{
    $known = innkeeper_known($params);
    return innkeeper_ask($params, $doing, 'GET', innkeeper_path($params) . '?userName=' . rawurlencode($known['userName']) . '&domain=' . rawurlencode($known['domain']));
}

/** A size for people, such as "1.4 GB". */
function innkeeper_size($bytes)
{
    $bytes = (float) $bytes;
    foreach (array('GB' => 1073741824, 'MB' => 1048576, 'KB' => 1024) as $unit => $many) {
        if ($bytes >= $many) {
            return rtrim(rtrim(number_format($bytes / $many, 1, '.', ''), '0'), '.') . ' ' . $unit;
        }
    }
    return (int) $bytes . ' B';
}

/** What the client sees beside the service: how much it uses, and how to get into the panel. */
function innkeeper_ClientArea(array $params)
{
    try {
        $answer = innkeeper_service($params, 'ClientArea');
        $s = $answer['service'];
        $used = (float) $s['diskBytes'];
        $limit = (float) $s['diskLimitBytes'];
        $vars = array(
            'innkeeper_problem' => '',
            'innkeeper_project' => (string) $s['projectName'],
            'innkeeper_domain' => (string) $s['domain'],
            'innkeeper_domain_problem' => (string) ($answer['domainProblem'] ?? ''),
            'innkeeper_suspended' => !empty($s['suspended']),
            'innkeeper_suspended_why' => (string) $s['suspendedWhy'],
            'innkeeper_disk' => innkeeper_size($used),
            'innkeeper_disk_limit' => $limit > 0 ? innkeeper_size($limit) : '',
            'innkeeper_disk_percent' => $limit > 0 ? (int) min(100, round($used * 100 / $limit)) : 0,
            'innkeeper_traffic' => innkeeper_size($s['trafficBytes']),
        );
    } catch (Throwable $e) {
        // What went wrong is for the staff, who find it in the log of modules.
        $vars = array('innkeeper_problem' => 'What it uses cannot be shown at this moment.');
    }
    $vars['innkeeper_open'] = 'clientarea.php?action=productdetails&id=' . (int) $params['serviceid'] . '&dosinglesignon=1';
    // The documentation has the first two. Newer versions are said to know the others, too.
    return array(
        'templatefile' => 'clientarea',
        'vars' => $vars,
        'tabOverviewModuleOutputTemplate' => 'clientarea.tpl',
        'templateVariables' => $vars,
    );
}

/** What the staff see beside the service. */
function innkeeper_AdminServicesTabFields(array $params)
{
    $show = function ($text) {
        return htmlspecialchars((string) $text, ENT_QUOTES, 'UTF-8');
    };
    try {
        $answer = innkeeper_service($params, 'AdminServicesTabFields');
        $s = $answer['service'];
        $state = 'It runs';
        if (!empty($s['leaves'])) {
            $state = 'It is about to be removed, once its last backup is made';
        } elseif (!empty($s['suspended'])) {
            $state = 'Suspended: ' . $show($s['suspendedWhy']);
        }
        $fields = array(
            'Project in Innkeeper' => '<a href="' . $show($s['url']) . '" target="_blank" rel="noopener">' . $show($s['projectName']) . '</a>, with the plan ' . $show($s['plan'] === '' ? 'of its own' : $s['plan']),
            'State in Innkeeper' => $state,
        );
        if (!empty($answer['domainProblem'])) {
            $fields['Its domain'] = $show($answer['domainProblem']);
        }
        return $fields;
    } catch (Throwable $e) {
        return array('Project in Innkeeper' => $show($e->getMessage()));
    }
}

/**
 * Once a day for each server: what all services use, for the bills and the pages of WHMCS. The
 * documentation says no units. These are megabytes, as WHMCS's pages show them.
 */
function innkeeper_UsageUpdate(array $params)
{
    $answer = innkeeper_ask($params, 'UsageUpdate', 'GET', '/elsewhere/services');
    foreach ($answer['services'] as $s) {
        if (!ctype_digit((string) $s['number'])) {
            continue; // WHMCS has not asked for it yet
        }
        WHMCS\Database\Capsule::table('tblhosting')
            ->where('id', (int) $s['number'])
            ->where('server', $params['serverid'])
            ->update(array(
                'diskusage' => (int) ceil($s['diskBytes'] / 1048576),
                'disklimit' => (int) floor($s['diskLimitBytes'] / 1048576),
                'bwusage' => (int) ceil($s['trafficBytes'] / 1048576),
                'bwlimit' => 0,
                'lastupdate' => date('Y-m-d H:i:s'),
            ));
    }
}

/** What is there, for the page of WHMCS that shows what does not fit. */
function innkeeper_ListAccounts(array $params)
{
    try {
        $accounts = array();
        $answer = innkeeper_ask($params, 'ListAccounts', 'GET', '/elsewhere/services');
        foreach ($answer['services'] as $s) {
            $accounts[] = array(
                'email' => (string) $s['email'],
                'username' => (string) $s['projectName'],
                'domain' => (string) $s['domain'],
                'uniqueIdentifier' => (string) $s['domain'],
                'product' => (string) $s['plan'],
                'primaryip' => (string) ($params['serverip'] ?? ''),
                'created' => date('Y-m-d H:i:s', (int) strtotime((string) $s['createdAt'])),
                'status' => empty($s['suspended']) ? WHMCS\Service\Status::ACTIVE : WHMCS\Service\Status::SUSPENDED,
            );
        }
        return array('success' => true, 'accounts' => $accounts);
    } catch (Throwable $e) {
        return array('success' => false, 'error' => $e->getMessage());
    }
}
