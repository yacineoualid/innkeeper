{* SPDX-License-Identifier: Apache-2.0 *}
{* What a client sees of a project in Innkeeper. Copy it into your theme's folder to change it. *}
<div class="innkeeper">
{if $innkeeper_problem}
    <p>{$innkeeper_problem|escape:'html'}</p>
{else}
    {if $innkeeper_suspended}
        <div class="alert alert-warning" role="status">
            <strong>It is suspended.</strong> {$innkeeper_suspended_why|escape:'html'}
        </div>
    {/if}
    {if $innkeeper_domain_problem}
        <div class="alert alert-info" role="status">{$innkeeper_domain_problem|escape:'html'}</div>
    {/if}
    <dl>
        <dt>Space</dt>
        <dd>
            {$innkeeper_disk|escape:'html'}{if $innkeeper_disk_limit} of {$innkeeper_disk_limit|escape:'html'}, which is {$innkeeper_disk_percent|escape:'html'}%{/if}
        </dd>
        <dt>Traffic this month</dt>
        <dd>{$innkeeper_traffic|escape:'html'}</dd>
    </dl>
{/if}
    <p>
        <a class="btn btn-primary" href="{$innkeeper_open|escape:'html'}" target="_blank" rel="noopener">Open the panel</a>
    </p>
</div>
