// HiveOps game script for IW4x.
//
// It talks to HiveOps only through dvars that HiveOps sets and reads over RCON,
// plus a few kinds of log line. It makes no connections, and writes files only
// when hiveops_stats is 2 or hiveops_live is 1.
//
//   hiveops_script   set by this script: its version, so HiveOps can find it
//   hiveops_command  set by HiveOps: "id|verb|slot|guid|argument"
//   hiveops_result   set by this script: "id|state|detail"
//   hiveops_radar    set by HiveOps: seconds to keep publishing positions
//   hiveops_radar_N  set by this script: "parts|map|game time/player/player/..."
//   hiveops_probe    set by HiveOps: an id to write to the log once
//   hiveops_hits     set by you in the server configuration: 1 writes hit lines
//   hiveops_stats    set by you in the server configuration: 1 writes statistics
//                    lines to the game log, 2 to a file of their own, for IW4x
//                    versions whose game log does not get lines from scripts
//   hiveops_live     set by you in the server configuration: 1 writes where players
//                    are to eight small files that are used in turn, for the live
//                    match view
//   hiveops_live_seq set by this script: the number of the last such file
//
// The way each action is done on IW4x, the angle samples and the latency probe
// follow the game scripts of IW4MAdmin (MIT licence, Copyright (c) RaidMax).

init()
{
	setDvar( "hiveops_script", "4" );
	setDvar( "hiveops_command", "" );
	setDvar( "hiveops_result", "" );
	setDvar( "hiveops_probe", "" );
	setDvar( "hiveops_radar", 0 );
	for ( i = 0; i < 4; i++ )
		setDvar( "hiveops_radar_" + i, "" );
	setDvarIfUninitialized( "hiveops_hits", 0 );
	setDvarIfUninitialized( "hiveops_stats", 0 );
	setDvarIfUninitialized( "hiveops_live", 0 );
	setDvarIfUninitialized( "hiveops_live_seq", 0 );

	// Decided once per map, so a change applies from the next map.
	level.hiveops_hits = getDvarInt( "hiveops_hits" ) == 1;
	level.hiveops_stats = getDvarInt( "hiveops_stats" );
	level.hiveops_live = getDvarInt( "hiveops_live" ) == 1;

	if ( level.hiveops_stats > 0 )
		startStats();

	if ( level.hiveops_live )
		level thread writeLive();

	level thread watchPlayers();
	level thread watchCommands();
	level thread watchRadar();
	level thread hookCallbacks();
}

watchPlayers()
{
	for ( ;; )
	{
		level waittill( "connected", player );

		// Bots play in the same matches, so their statistics count too.
		if ( level.hiveops_stats > 0 )
			player thread watchShots();

		if ( level.hiveops_live )
			player thread watchLiveShots();

		if ( player isTestClient() )
			continue;

		player thread watchSpawns();

		if ( level.hiveops_hits )
		{
			player thread watchAngles();
			player thread watchAttack();
		}
	}
}

// Death ends noclip and hiding. A lock lasts until it is lifted or the map ends.
watchSpawns()
{
	self endon( "disconnect" );

	for ( ;; )
	{
		self waittill( "spawned_player" );

		if ( isDefined( self.hiveops_flying ) )
			self setFlying( false );

		self.hiveops_hidden = undefined;

		if ( isDefined( self.hiveops_locked ) )
		{
			wait 0.05;
			self freezeControls( true );
		}

		self updateProtection();
	}
}

// ---------------------------------------------------------------- commands

watchCommands()
{
	for ( ;; )
	{
		wait 0.05;

		probe = getDvar( "hiveops_probe" );
		if ( probe != "" )
		{
			setDvar( "hiveops_probe", "" );
			logPrint( "HIVEOPS;P;" + probe + "\n" );
		}

		command = getDvar( "hiveops_command" );
		if ( command != "" )
		{
			setDvar( "hiveops_command", "" );
			level thread runCommand( strTok( command, "|" ) );
		}
	}
}

answer( id, state, detail )
{
	setDvar( "hiveops_result", id + "|" + state + "|" + detail );
}

// A slot can change hands, so the identity must match too. HiveOps sends "bot"
// for a bot, whose identity in the player list is not its own.
findPlayer( slot, guid )
{
	foreach ( player in level.players )
	{
		if ( player getEntityNumber() != int( slot ) )
			continue;

		if ( guid == "bot" )
		{
			if ( player isTestClient() )
				return player;
			return undefined;
		}

		if ( isDefined( player.guid ) && toLower( player.guid ) == toLower( guid ) )
			return player;
	}

	return undefined;
}

runCommand( part )
{
	if ( part.size < 5 )
		return;

	id = part[ 0 ];
	verb = part[ 1 ];
	argument = part[ 4 ];
	player = findPlayer( part[ 2 ], part[ 3 ] );

	if ( !isDefined( player ) )
	{
		answer( id, "no", "gone" );
		return;
	}

	// Only these work on somebody who is dead or watching.
	if ( verb != "alert" && verb != "spectator" && verb != "team" && !isAlive( player ) )
	{
		answer( id, "no", "dead" );
		return;
	}

	switch ( verb )
	{
		case "alert":
			player thread maps\mp\gametypes\_hud_message::oldNotifyMessage( "Alert!", argument, "compass_waypoint_target", ( 1, 0, 0 ), "ui_mp_nukebomb_timer", 7.5 );
			answer( id, "ok", "done" );
			return;

		case "give":
			player giveWeapon( argument );
			if ( !player hasWeapon( argument ) )
			{
				answer( id, "no", "weapon" );
				return;
			}
			player switchToWeapon( argument );
			answer( id, "ok", "done" );
			return;

		case "take":
			player takeAllWeapons();
			answer( id, "ok", "done" );
			return;

		case "kill":
			player.hiveops_safe = undefined;
			player suicide();
			answer( id, "ok", "done" );
			return;

		case "team":
			if ( player.pers[ "team" ] == "allies" )
				player [[ level.axis ]]();
			else if ( player.pers[ "team" ] == "axis" )
				player [[ level.allies ]]();
			else
			{
				answer( id, "no", "team" );
				return;
			}
			answer( id, "ok", player.pers[ "team" ] );
			return;

		case "spectator":
			if ( player.pers[ "team" ] == "spectator" )
			{
				answer( id, "no", "spectator" );
				return;
			}
			player [[ level.spectator ]]();
			answer( id, "ok", "done" );
			return;

		case "lock":
			if ( isDefined( player.hiveops_locked ) )
			{
				player.hiveops_locked = undefined;
				player freezeControls( false );
				answer( id, "ok", "off" );
			}
			else
			{
				player.hiveops_locked = true;
				player freezeControls( true );
				answer( id, "ok", "on" );
			}
			player updateProtection();
			return;

		case "noclip":
			if ( isDefined( player.hiveops_flying ) )
			{
				player setFlying( false );
				answer( id, "ok", "off" );
			}
			else
			{
				player setFlying( true );
				answer( id, "ok", "on" );
			}
			player updateProtection();
			return;

		case "hide":
			if ( isDefined( player.hiveops_hidden ) )
			{
				player.hiveops_hidden = undefined;
				answer( id, "ok", "off" );
			}
			else
			{
				player.hiveops_hidden = true;
				answer( id, "ok", "on" );
			}
			player updateProtection();
			return;

		case "goto":
			at = strTok( argument, "," );
			if ( at.size != 3 )
			{
				answer( id, "no", "place" );
				return;
			}
			player setOrigin( ( int( at[ 0 ] ), int( at[ 1 ] ), int( at[ 2 ] ) ) );
			answer( id, "ok", "done" );
			return;

		case "to":
			// The argument is the other player: "slot,guid".
			at = strTok( argument, "," );
			if ( at.size == 2 )
				other = findPlayer( at[ 0 ], at[ 1 ] );
			else
				other = undefined;
			if ( !isDefined( other ) || !isAlive( other ) )
			{
				answer( id, "no", "other" );
				return;
			}
			player setOrigin( other getOrigin() );
			answer( id, "ok", "done" );
			return;
	}

	answer( id, "no", "verb" );
}

// clientflags is a field that IW4x adds. Bit 1 is its noclip flag.
setFlying( on )
{
	if ( on )
	{
		self.hiveops_flying = true;
		self.clientflags |= 1;
	}
	else
	{
		self.hiveops_flying = undefined;
		self.clientflags &= ~1;
	}
}

// A locked player cannot fight back, and a hidden one should not be in the fight.
updateProtection()
{
	if ( isDefined( self.hiveops_flying ) || isDefined( self.hiveops_hidden ) )
		self hide();
	else
		self show();

	if ( isDefined( self.hiveops_flying ) || isDefined( self.hiveops_hidden ) || isDefined( self.hiveops_locked ) )
		self.hiveops_safe = true;
	else
		self.hiveops_safe = undefined;
}

// ------------------------------------------------------------------- radar

// Positions are published only while somebody has the radar page open. HiveOps
// keeps setting the number of seconds, and this counts it down to nothing.
watchRadar()
{
	for ( ;; )
	{
		wait 1;

		left = getDvarInt( "hiveops_radar" );
		if ( left <= 0 )
			continue;

		setDvar( "hiveops_radar", left - 1 );
		publishRadar();
	}
}

publishRadar()
{
	parts = [];
	text = "";

	foreach ( player in level.players )
	{
		if ( !isDefined( player.guid ) || !isDefined( player.pers[ "team" ] ) )
			continue;

		alive = 0;
		weapon = "none";
		if ( isAlive( player ) )
		{
			alive = 1;
			weapon = player getCurrentWeapon();
		}

		origin = player getOrigin();
		angles = player getPlayerAngles();
		entry = player getEntityNumber() + "," + player.guid + "," + player.pers[ "team" ] + "," + int( origin[ 0 ] ) + "," + int( origin[ 1 ] ) + "," + int( angles[ 1 ] ) + "," + alive + "," + player.kills + "," + player.deaths + "," + player.score + "," + weapon;

		// Longer dvar values are cut off by the game.
		if ( text.size + entry.size > 850 )
		{
			parts[ parts.size ] = text;
			text = "";
		}
		text += "/" + entry;
	}

	parts[ parts.size ] = text;

	for ( i = 0; i < parts.size && i < 4; i++ )
		setDvar( "hiveops_radar_" + i, parts.size + "|" + getDvar( "mapname" ) + "|" + getTime() + parts[ i ] );
}

// -------------------------------------------------------------------- hits

// IW4MAdmin and Bot Warfare replace the same callbacks just after the match
// starts. Waiting a little longer and calling what was there keeps them working.
hookCallbacks()
{
	level waittill( "prematch_over" );
	wait 0.15;

	level.hiveops_damage = level.callbackPlayerDamage;
	level.callbackPlayerDamage = ::onDamage;

	if ( level.hiveops_hits || level.hiveops_stats > 0 || level.hiveops_live )
	{
		level.hiveops_killed = level.callbackPlayerKilled;
		level.callbackPlayerKilled = ::onKilled;
	}
}

onDamage( eInflictor, eAttacker, iDamage, iDFlags, sMeansOfDeath, sWeapon, vPoint, vDir, sHitLoc, psOffsetTime )
{
	if ( isDefined( self.hiveops_safe ) )
		return;

	// The killing hit is reported by onKilled.
	if ( level.hiveops_hits && self.health - iDamage > 0 )
		self reportHit( "D", eAttacker, sMeansOfDeath, sWeapon, sHitLoc );

	before = self.health;
	self [[ level.hiveops_damage ]]( eInflictor, eAttacker, iDamage, iDFlags, sMeansOfDeath, sWeapon, vPoint, vDir, sHitLoc, psOffsetTime );

	if ( level.hiveops_stats > 0 && before > 0 && self.health < before )
		self countDamage( eAttacker, before - self.health, sMeansOfDeath, sWeapon, sHitLoc );
}

onKilled( eInflictor, eAttacker, iDamage, sMeansOfDeath, sWeapon, vDir, sHitLoc, psOffsetTime, deathAnimDuration )
{
	if ( level.hiveops_hits )
		self reportHit( "K", eAttacker, sMeansOfDeath, sWeapon, sHitLoc );
	if ( level.hiveops_stats > 0 )
		self reportPlaces( eAttacker, sMeansOfDeath, sWeapon, sHitLoc );
	if ( level.hiveops_live )
		self reportLiveKill( eAttacker, sMeansOfDeath, sWeapon, sHitLoc );
	self [[ level.hiveops_killed ]]( eInflictor, eAttacker, iDamage, sMeansOfDeath, sWeapon, vDir, sHitLoc, psOffsetTime, deathAnimDuration );
}

reportHit( kind, attacker, means, weapon, location )
{
	if ( means != "MOD_PISTOL_BULLET" && means != "MOD_RIFLE_BULLET" && means != "MOD_HEAD_SHOT" )
		return;
	if ( location == "none" || location == "shield" )
		return;
	if ( !isDefined( attacker ) || !isPlayer( attacker ) || attacker == self || !isDefined( attacker.hiveops_angles ) )
		return;
	if ( level.teamBased && attacker.pers[ "team" ] == self.pers[ "team" ] )
		return;
	if ( !isAlive( attacker ) || maps\mp\_utility::isKillstreakWeapon( weapon ) )
		return;

	range = distance( attacker getTagOrigin( "tag_eye" ), self getTagOrigin( boneOf( location ) ) );
	line = "HIVEOPS;H;1;" + kind + ";" + attacker.guid + ";" + self.guid + ";" + weapon + ";" + location + ";" + means + ";" + getTime() + ";" + int( range ) + ";" + attacker.hiveops_attack + ";" + angleText( attacker getPlayerAngles() );
	attacker thread finishHit( line, attacker.hiveops_frame );
}

// Two samples before the hit, the one at the hit and two after it.
finishHit( line, frame )
{
	self endon( "disconnect" );
	wait 0.15;

	for ( i = frame - 2; i <= frame + 2; i++ )
		line += ";" + angleText( self.hiveops_angles[ ( i + 20 ) % 20 ] );

	logPrint( line + "\n" );
}

angleText( angles )
{
	return angles[ 0 ] + "," + angles[ 1 ] + "," + angles[ 2 ];
}

watchAngles()
{
	self endon( "disconnect" );

	self.hiveops_angles = [];
	for ( i = 0; i < 20; i++ )
		self.hiveops_angles[ i ] = self getPlayerAngles();

	self.hiveops_frame = 0;
	for ( ;; )
	{
		wait 0.05;
		next = ( self.hiveops_frame + 1 ) % 20;
		self.hiveops_angles[ next ] = self getPlayerAngles();
		self.hiveops_frame = next;
	}
}

// The game time of the last press of the attack button on this map, or 0.
watchAttack()
{
	self endon( "disconnect" );

	self.hiveops_attack = 0;
	self notifyOnPlayerCommand( "hiveops_attack", "+attack" );
	for ( ;; )
	{
		self waittill( "hiveops_attack" );
		self.hiveops_attack = getTime();
	}
}

boneOf( location )
{
	switch ( location )
	{
		case "helmet": return "j_helmet";
		case "head": return "j_head";
		case "neck": return "j_neck";
		case "torso_upper": return "j_spineupper";
		case "torso_lower": return "j_spinelower";
		case "right_arm_upper": return "j_shoulder_ri";
		case "left_arm_upper": return "j_shoulder_le";
		case "right_arm_lower": return "j_elbow_ri";
		case "left_arm_lower": return "j_elbow_le";
		case "right_hand": return "j_wrist_ri";
		case "left_hand": return "j_wrist_le";
		case "right_leg_upper": return "j_hip_ri";
		case "left_leg_upper": return "j_hip_le";
		case "right_leg_lower": return "j_knee_ri";
		case "left_leg_lower": return "j_knee_le";
		case "right_foot": return "j_ankle_ri";
		case "left_foot": return "j_ankle_le";
	}
	return "tag_origin";
}

// -------------------------------------------------------------- live match

// Five times a second is enough to follow people smoothly. A second of the match
// is one file, and after the eighth the first is used again, so nothing grows and
// HiveOps can miss a few seconds without losing any.
//
//   L;1;number;match;map;game type;team based
//   T;game time;score of allies;score of axis;milliseconds left
//   P;slot;guid;team;kills;deaths;score;weapon;name
//   S;game time/slot,x,y,z,yaw,pitch,flags/...
//   K;game time;slot of the attacker or -1;slot;weapon;means;location
//   E;number
writeLive()
{
	level.hiveops_kills = [];

	if ( !isDefined( game[ "hiveops_live" ] ) )
		game[ "hiveops_live" ] = "l" + randomInt( 1000000000 );

	port = getDvar( "net_port" );
	if ( port == "" )
		port = "server";

	for ( ;; )
	{
		samples = [];
		for ( i = 0; i < 5; i++ )
		{
			wait 0.2;
			samples[ i ] = liveSample();
		}

		number = getDvarInt( "hiveops_live_seq" ) + 1;
		if ( number > 1000000000 )
			number = 1;
		setDvar( "hiveops_live_seq", number );
		file = "hiveops/live_" + port + "_" + ( number % 8 ) + ".txt";

		// All in one frame, so HiveOps hardly ever finds half a file. It checks
		// the number at both ends anyway.
		FileWrite( file, "L;1;" + number + ";" + game[ "hiveops_live" ] + ";" + getDvar( "mapname" ) + ";" + getDvar( "g_gametype" ) + ";" + level.teamBased + "\n" + liveScores(), "write" );
		FileWrite( file, livePlayers(), "append" );
		foreach ( sample in samples )
			FileWrite( file, sample, "append" );

		kills = "";
		foreach ( kill in level.hiveops_kills )
			kills += kill;
		level.hiveops_kills = [];
		FileWrite( file, kills + "E;" + number + "\n", "append" );
	}
}

liveScores()
{
	allies = 0;
	axis = 0;
	if ( level.teamBased )
	{
		allies = getTeamScore( "allies" );
		axis = getTeamScore( "axis" );
	}

	left = -1;
	if ( maps\mp\_utility::getTimeLimit() > 0 )
		left = int( maps\mp\gametypes\_gamelogic::getTimeRemaining() );

	return "T;" + getTime() + ";" + allies + ";" + axis + ";" + left + "\n";
}

livePlayers()
{
	text = "";
	foreach ( player in level.players )
	{
		if ( !isDefined( player.guid ) || !isDefined( player.pers[ "team" ] ) )
			continue;

		weapon = "none";
		if ( isAlive( player ) )
			weapon = player getCurrentWeapon();
		text += "P;" + player getEntityNumber() + ";" + player.guid + ";" + player.pers[ "team" ] + ";" + player.kills + ";" + player.deaths + ";" + player.score + ";" + weapon + ";" + plainName( player.name ) + "\n";
	}
	return text;
}

// Only the living are listed. Flags: 1 crouching, 2 lying, 4 looking through the
// sight, 8 fired since the last time.
liveSample()
{
	text = "S;" + getTime();
	foreach ( player in level.players )
	{
		if ( !isAlive( player ) || !isDefined( player.pers[ "team" ] ) || player.pers[ "team" ] == "spectator" )
			continue;

		// Staff who hid themselves should not be given away here.
		if ( isDefined( player.hiveops_hidden ) )
			continue;

		flags = 0;
		stance = player getStance();
		if ( stance == "crouch" )
			flags = 1;
		else if ( stance == "prone" )
			flags = 2;
		if ( player playerADS() > 0.5 )
			flags += 4;
		if ( isDefined( player.hiveops_shot ) )
			flags += 8;
		player.hiveops_shot = undefined;

		origin = player getOrigin();
		angles = player getPlayerAngles();
		text += "/" + player getEntityNumber() + "," + placeText( origin ) + "," + int( angles[ 1 ] ) + "," + int( angles[ 0 ] ) + "," + flags;
	}
	return text + "\n";
}

watchLiveShots()
{
	self endon( "disconnect" );

	for ( ;; )
	{
		self waittill( "weapon_fired" );
		self.hiveops_shot = true;
	}
}

reportLiveKill( attacker, means, weapon, location )
{
	by = -1;
	if ( isDefined( attacker ) && !isPlayer( attacker ) && isDefined( attacker.owner ) )
		attacker = attacker.owner;
	if ( isDefined( attacker ) && isPlayer( attacker ) )
		by = attacker getEntityNumber();

	level.hiveops_kills[ level.hiveops_kills.size ] = "K;" + getTime() + ";" + by + ";" + self getEntityNumber() + ";" + weapon + ";" + means + ";" + location + "\n";
}

// -------------------------------------------------------------- statistics

// What the game log lacks: results, shots, called killstreaks and where players
// were when somebody was killed. With hiveops_stats 2 the kills and hits follow as
// well, because an IW4x version that ignores logPrint does not write those either.
startStats()
{
	level.hiveops_fired = [];
	level.hiveops_struck = [];
	level.hiveops_buffer = "";

	// game[] outlives the rounds of a match, but not the map.
	if ( !isDefined( game[ "hiveops_match" ] ) )
		game[ "hiveops_match" ] = "m" + randomInt( 1000000000 ) + "_" + randomInt( 1000000000 );

	statLine( "M;" + game[ "hiveops_match" ] + ";" + getDvar( "mapname" ) + ";" + getDvar( "g_gametype" ) );

	if ( level.hiveops_stats == 2 )
	{
		ReplaceFunc( maps\mp\gametypes\_damage::logPrintPlayerDeath, ::writeDeath );
		level thread writeFile();
	}

	level thread watchResult();
	level thread watchStats();
	level thread wrapKillstreaks();
}

statLine( text )
{
	text = "HIVEOPS;S;1;" + text + "\n";

	if ( level.hiveops_stats != 2 )
	{
		logPrint( text );
		return;
	}

	seconds = int( getTime() / 1000 );
	minutes = int( seconds / 60 );
	seconds -= minutes * 60;
	if ( seconds < 10 )
		seconds = "0" + seconds;

	text = minutes + ":" + seconds + " " + text;
	if ( level.hiveops_buffer.size + text.size > 900 )
		flushFile();
	level.hiveops_buffer += text;
}

// The file is userraw/scriptdata/hiveops/stats_<port>.log, or the same inside
// the mod folder when the server runs a mod.
flushFile()
{
	if ( level.hiveops_buffer == "" )
		return;

	port = getDvar( "net_port" );
	if ( port == "" )
		port = "server";
	FileWrite( "hiveops/stats_" + port + ".log", level.hiveops_buffer, "append" );
	level.hiveops_buffer = "";
}

writeFile()
{
	for ( ;; )
	{
		flushFile();
		wait 1;
	}
}

// Shots go out twice a minute and at the end of every round. The match line is
// repeated so that HiveOps knows the statistics are still being written.
watchStats()
{
	level thread writeShotsAtEnd();

	for ( i = 1;; i++ )
	{
		wait 30;
		writeShots();
		if ( i % 10 == 0 )
			statLine( "M;" + game[ "hiveops_match" ] + ";" + getDvar( "mapname" ) + ";" + getDvar( "g_gametype" ) );
	}
}

writeShotsAtEnd()
{
	level waittill( "game_ended" );
	writeShots();
}

writeShots()
{
	fired = level.hiveops_fired;
	struck = level.hiveops_struck;
	level.hiveops_fired = [];
	level.hiveops_struck = [];

	foreach ( key, count in fired )
	{
		hits = 0;
		if ( isDefined( struck[ key ] ) )
			hits = struck[ key ];
		statLine( "F;" + key + ";" + count + ";" + hits );
	}

	foreach ( key, count in struck )
	{
		if ( !isDefined( fired[ key ] ) )
			statLine( "F;" + key + ";0;" + count );
	}
}

watchShots()
{
	self endon( "disconnect" );

	if ( !isDefined( self.guid ) )
		return;

	// The game log names everybody who joins, but the file has to do it itself.
	if ( level.hiveops_stats == 2 )
		statLine( "N;" + self.guid + ";" + plainName( self.name ) );

	for ( ;; )
	{
		self waittill( "weapon_fired" );

		weapon = self getCurrentWeapon();
		if ( !firesBullets( weapon ) )
			continue;

		key = self.guid + ";" + weapon;
		if ( isDefined( level.hiveops_fired[ key ] ) )
			level.hiveops_fired[ key ]++;
		else
			level.hiveops_fired[ key ] = 1;
	}
}

firesBullets( weapon )
{
	if ( weapon == "none" || maps\mp\_utility::isKillstreakWeapon( weapon ) )
		return false;

	switch ( weaponClass( weapon ) )
	{
		case "rifle":
		case "smg":
		case "mg":
		case "pistol":
		case "sniper":
		case "spread":
			return true;
	}
	return false;
}

// Runs on the player who was hit, after the game took the health away.
countDamage( attacker, damage, means, weapon, location )
{
	if ( !isDefined( attacker ) || !isPlayer( attacker ) || !isDefined( attacker.guid ) || attacker == self )
		return;

	// A killing hit is part of the death line.
	if ( level.hiveops_stats == 2 && self.health > 0 )
		statLine( "D;" + self whoIs() + ";" + attacker whoIs() + ";" + weapon + ";" + damage + ";" + means + ";" + location );

	if ( level.teamBased && attacker.pers[ "team" ] == self.pers[ "team" ] )
		return;
	if ( means != "MOD_PISTOL_BULLET" && means != "MOD_RIFLE_BULLET" && means != "MOD_HEAD_SHOT" )
		return;
	if ( !firesBullets( weapon ) )
		return;

	// Several pellets, or one bullet through two players, are one shot that hit.
	if ( isDefined( attacker.hiveops_struck ) && attacker.hiveops_struck == getTime() )
		return;
	attacker.hiveops_struck = getTime();

	key = attacker.guid + ";" + weapon;
	if ( isDefined( level.hiveops_struck[ key ] ) )
		level.hiveops_struck[ key ]++;
	else
		level.hiveops_struck[ key ] = 1;
}

// Where both players were, for maps and for camping: the attacker's eyes and the
// place that was hit, as IW4MAdmin's script measures them. Then the game time,
// whether a killstreak did it, and how far the attacker looked through the sight.
reportPlaces( attacker, means, weapon, location )
{
	if ( means == "MOD_FALLING" || !isDefined( attacker ) )
		return;

	streak = !isPlayer( attacker ) || maps\mp\_utility::isKillstreakWeapon( weapon );
	if ( !isPlayer( attacker ) && isDefined( attacker.owner ) )
		attacker = attacker.owner;
	if ( !isPlayer( attacker ) || attacker == self || !isDefined( attacker.guid ) || !isDefined( self.guid ) )
		return;

	line = "P;" + attacker.guid + ";" + self.guid + ";" + placeText( attacker getTagOrigin( "tag_eye" ) ) + ";" + placeText( self getTagOrigin( boneOf( location ) ) );
	line += ";" + getTime() + ";" + streak + ";" + attacker playerADS();
	level thread writePlaces( line );
}

// The game writes the death itself in this same frame. This line has to follow it.
writePlaces( line )
{
	wait 0.05;
	statLine( line );
}

placeText( place )
{
	return int( place[ 0 ] ) + "," + int( place[ 1 ] ) + "," + int( place[ 2 ] );
}

// Takes the place of the game's own function, which only writes the log line.
writeDeath( lifeId, attacker, damage, means, weapon, primaryWeapon, location )
{
	if ( isDefined( attacker ) && isPlayer( attacker ) )
		by = attacker whoIs();
	else
		by = ";-1;world;";

	statLine( "K;" + self whoIs() + ";" + by + ";" + weapon + ";" + damage + ";" + means + ";" + location );
}

// guid;slot;team;name, in the order the game log has them.
whoIs()
{
	return self.guid + ";" + self getEntityNumber() + ";" + self.team + ";" + plainName( self.name );
}

plainName( name )
{
	text = "";
	foreach ( part in strTok( name, ";" ) )
		text += part;
	return text;
}

// The game sends this once, after the last round.
watchResult()
{
	level waittill( "game_win", winner );

	if ( level.teamBased )
		statLine( "G;" + getTeamScore( "allies" ) + ";" + getTeamScore( "axis" ) );

	foreach ( player in level.players )
	{
		if ( !isDefined( player.guid ) || isDefined( player.connectedPostGame ) )
			continue;

		team = player.pers[ "team" ];
		if ( !isDefined( team ) || ( team != "allies" && team != "axis" ) )
			continue;

		result = "loss";
		if ( !isDefined( winner ) )
			result = "draw";
		else if ( isString( winner ) )
		{
			if ( winner == team )
				result = "win";
			else if ( winner != "allies" && winner != "axis" )
				result = "draw";
		}
		else if ( winner == player )
			result = "win";

		statLine( "R;" + player.guid + ";" + result );
	}
}

// Every killstreak has a function that says whether it was used. The names are
// in the game's mp/killstreakTable.csv. Bot Warfare replaces one of them during
// the first second, so this waits a little longer and calls what is there.
wrapKillstreaks()
{
	wait 2;

	if ( !isDefined( level.killstreakFuncs ) )
		return;

	level.hiveops_streaks = [];
	wrapKillstreak( "uav", ::useUav );
	wrapKillstreak( "counter_uav", ::useCounterUav );
	wrapKillstreak( "airdrop", ::useAirdrop );
	wrapKillstreak( "airdrop_mega", ::useAirdropMega );
	wrapKillstreak( "airdrop_sentry_minigun", ::useAirdropSentry );
	wrapKillstreak( "sentry", ::useSentry );
	wrapKillstreak( "predator_missile", ::usePredator );
	wrapKillstreak( "precision_airstrike", ::usePrecision );
	wrapKillstreak( "harrier_airstrike", ::useHarrier );
	wrapKillstreak( "stealth_airstrike", ::useStealth );
	wrapKillstreak( "helicopter", ::useHelicopter );
	wrapKillstreak( "helicopter_flares", ::useHelicopterFlares );
	wrapKillstreak( "helicopter_minigun", ::useHelicopterMinigun );
	wrapKillstreak( "ac130", ::useAc130 );
	wrapKillstreak( "emp", ::useEmp );
	wrapKillstreak( "nuke", ::useNuke );
}

wrapKillstreak( name, replacement )
{
	if ( !isDefined( level.killstreakFuncs[ name ] ) )
		return;

	level.hiveops_streaks[ name ] = level.killstreakFuncs[ name ];
	level.killstreakFuncs[ name ] = replacement;
}

useKillstreak( name, lifeId )
{
	used = self [[ level.hiveops_streaks[ name ] ]]( lifeId );
	if ( !isDefined( used ) )
		return;

	if ( used && isDefined( self ) && isDefined( self.guid ) )
		statLine( "U;" + self.guid + ";" + name );
	return used;
}

useUav( lifeId ) { return self useKillstreak( "uav", lifeId ); }
useCounterUav( lifeId ) { return self useKillstreak( "counter_uav", lifeId ); }
useAirdrop( lifeId ) { return self useKillstreak( "airdrop", lifeId ); }
useAirdropMega( lifeId ) { return self useKillstreak( "airdrop_mega", lifeId ); }
useAirdropSentry( lifeId ) { return self useKillstreak( "airdrop_sentry_minigun", lifeId ); }
useSentry( lifeId ) { return self useKillstreak( "sentry", lifeId ); }
usePredator( lifeId ) { return self useKillstreak( "predator_missile", lifeId ); }
usePrecision( lifeId ) { return self useKillstreak( "precision_airstrike", lifeId ); }
useHarrier( lifeId ) { return self useKillstreak( "harrier_airstrike", lifeId ); }
useStealth( lifeId ) { return self useKillstreak( "stealth_airstrike", lifeId ); }
useHelicopter( lifeId ) { return self useKillstreak( "helicopter", lifeId ); }
useHelicopterFlares( lifeId ) { return self useKillstreak( "helicopter_flares", lifeId ); }
useHelicopterMinigun( lifeId ) { return self useKillstreak( "helicopter_minigun", lifeId ); }
useAc130( lifeId ) { return self useKillstreak( "ac130", lifeId ); }
useEmp( lifeId ) { return self useKillstreak( "emp", lifeId ); }
useNuke( lifeId ) { return self useKillstreak( "nuke", lifeId ); }
