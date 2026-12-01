-- The bridge of the airship Wren, where the whole game is played.
--
-- The game's state is one record kept in the hidden "Game state" part, so
-- it lasts for the visit (each browser tab, or each agent, has its own).
-- Every button loads it, changes it, and stores it back, which redraws the
-- card.

on openCard
  show(load())
end openCard

function load
  return text "state"
end load

function store s
  set text "state" to s
  show(s)
end store

-- ---------------------------------------------------------------------------
-- Starting and ending

function newGame
  set s to load()
  if s is not empty and s.phase is not "over" then
    if not confirm("Abandon Captain " & s.captain & "'s season and start a new one?") then
      return
    end if
  end if
  set name to text.trim(ask "Who is taking command of the Wren? (your captain's name)")
  if name is empty then
    notify "The Wren stays at anchor until a captain gives their name"
    return
  end if
  set s to {
    captain: name,
    day: 1,
    port: "halcyon",
    cash: startingCash(),
    hull: 100,
    hold: startingHold(),
    expansions: 0,
    cargo: {tea: 0, copper: 0, orchids: 0, clockwork: 0, salt: 0},
    paid: {tea: 0, copper: 0, orchids: 0, clockwork: 0, salt: 0},
    prices: {},
    events: [],
    news: [],
    phase: "docked",
    toll: 0,
    dest: "",
    daysLeft: 0,
    outcome: "",
    score: 0,
  }
  set s.prices to marketPrices(s)
  append(
    s.news,
    "Captain " & name & " takes command of the Wren at Port Halcyon with "
    & money(s.cash) & " and an empty hold. The Guild grants a charter to any captain who ends the "
    & seasonLength() & "-day season with " & money(charterTarget()) & ".",
  )
  append(s.news, rumour(s))
  store(s)
end newGame

-- finish ends the season, writes it in the Guild ledger, and says how it
-- went. The outcome is chartered (a win), grounded or stranded (losses), or
-- wrecked (the worst loss).
function finish s, outcome
  set s.phase to "over"
  set s.outcome to outcome
  if outcome is "wrecked" then
    set s.score to 0
  else
    set s.score to s.cash
  end if
  set entry to new record in "captain"
  set entry.captain to s.captain
  set entry.score to s.score
  set entry.outcome to outcome
  set entry.days to s.day
  set entry.playedOn to the date
  try
    save entry
  catch err
    append(s.news, "(The Guild clerk could not file your season: " & err.message & ")")
  end try
  if outcome is "chartered" then
    set verdict to "YOU WIN! The Guild grants Captain " & s.captain & " a charter. Final purse: "
      & money(s.score) & "."
  else if outcome is "grounded" then
    set verdict to "GAME OVER. The season ends with " & money(s.score) & ", short of the "
      & money(charterTarget()) & " charter. The Wren is grounded for the winter."
  else if outcome is "stranded" then
    set verdict to "GAME OVER. Stranded at " & portName(s.port)
      & " with no cargo and too little for lift gas."
  else
    set verdict to "GAME OVER. The Wren breaks apart in the sky. The Guild records a purse of "
      & money(0) & "."
  end if
  append(s.news, verdict)
  notify verdict
end finish

function closeBooks
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "You can only close the books while docked"
    return
  end if
  if s.day < seasonLength() then
    if not confirm("Retire on day " & s.day & ", selling all cargo here, and end the season?") then
      return
    end if
  end if
  set s.news to []
  set sold to sellEverything(s)
  if sold > 0 then
    append(s.news, "You sell the last " & plural(sold, "crate") & " on the quay.")
  end if
  if s.cash >= charterTarget() then
    finish(s, "chartered")
  else
    finish(s, "grounded")
  end if
  store(s)
end closeBooks

function sellEverything s
  set sold to 0
  repeat for each g in goods()
    set n to s.cargo[g]
    if n > 0 then
      set s.cash to s.cash + saleTake(s.prices[g], n)
      set s.prices[g] to afterSale(s.prices[g], n)
      set s.cargo[g] to 0
      set s.paid[g] to 0
      set sold to sold + n
    end if
  end repeat
  return sold
end sellEverything

-- ---------------------------------------------------------------------------
-- Markets

-- cargoValue is what the cargo cost.
function cargoValue s
  set v to 0
  repeat for each g in goods()
    set v to v + s.paid[g]
  end repeat
  return v
end cargoValue

function cargoCount s
  set n to 0
  repeat for each g in goods()
    set n to n + s.cargo[g]
  end repeat
  return n
end cargoCount

-- marketPrices rolls today's prices at the ship's port: the island's usual
-- price, give or take a fifth, times any shortage or glut in force.
function marketPrices s
  set prices to {}
  repeat for each g in goods()
    set p to basePrice(g) * factor(s.port, g) * random.number(80, 120) / 100
    repeat for each e in s.events
      if e.port is s.port and e.good is g and e.until >= s.day then
        set p to p * e.mult
      end if
    end repeat
    set prices[g] to atLeast(round(p), 1)
  end repeat
  return prices
end marketPrices

-- rumour may start a shortage or a glut somewhere, lasting a few days, and
-- says so; otherwise it passes on idle dockside talk.
function rumour s
  if not random.chance(0.6) then
    return random.pick(
      [
        "The dockhands talk of nothing but the weather.",
        "A street preacher warns that the islands will drift apart. Nobody listens.",
        "The harbourmaster yawns. Quiet day for news.",
        "Gulls steal a pie from the Guild clerk. No other news.",
      ],
    )
  end if
  set place to random.pick(ports())
  set g to random.pick(goods())
  set until to s.day + random.number(3, 6)
  if random.chance(0.6) then
    set mult to random.number(20, 30) / 10
    set what to "a shortage of " & goodName(g) & " in " & portName(place)
      & ": prices up to " & mult & " times usual"
  else
    set mult to random.number(35, 50) / 100
    set what to "a glut of " & goodName(g) & " in " & portName(place)
      & ": prices down to " & format.percent(mult) & " of usual"
  end if
  append(s.events, {port: place, good: g, mult: mult, until: until})
  return "Rumour on the mooring lines: " & what & ", until day " & until & "."
end rumour

function buy g
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "You can only trade while docked"
    return
  end if
  set price to s.prices[g]
  set room to s.hold - cargoCount(s)
  set most to atMost(room, round((s.cash - s.cash mod price) / price))
  repeat while most > 0 and buyCost(price, most) > s.cash
    set most to most - 1
  end repeat
  if most < 1 then
    if room < 1 then
      notify "The hold is full"
    else
      notify "You cannot afford a crate of " & goodName(g) & " at " & money(price)
    end if
    return
  end if
  set answer to ask "Buy how many crates of " & goodName(g) & " at " & money(price)
    & " each? Each crate you buy pushes the price up 1%. You can take up to " & most
    & " (" & money(buyCost(price, most)) & "). (a number, or max)"
  set n to crates(answer, most)
  if n is empty then
    return
  end if
  if n > most then
    notify "You can take at most " & plural(most, "crate") & " of " & goodName(g)
    return
  end if
  set cost to buyCost(price, n)
  set s.cash to s.cash - cost
  set s.cargo[g] to s.cargo[g] + n
  set s.paid[g] to s.paid[g] + cost
  set s.prices[g] to round(price * (1 + n / 100))
  set s.news to [
    "You buy " & plural(n, "crate") & " of " & goodName(g) & " for " & money(cost)
    & ". The price here rises to " & money(s.prices[g]) & ".",
  ]
  if s.cash < gasCost(s, 1) then
    append(s.news, "Careful: that leaves too little for lift gas. Sell something before you sail.")
  end if
  store(s)
end buy

-- buyCost is what n crates cost when each one bought pushes the price up 1%.
function buyCost price, n
  return round(n * price * (1 + (n - 1) / 200))
end buyCost

-- saleTake is what n crates fetch when each one sold pushes the price down 1%.
function saleTake price, n
  return round(n * price * atLeast(1 - (n - 1) / 200, 0.5))
end saleTake

-- afterSale is the price once n crates have been sold.
function afterSale price, n
  return atLeast(round(price * (1 - n / 100)), 1)
end afterSale

function sell g
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "You can only trade while docked"
    return
  end if
  set held to s.cargo[g]
  if held < 1 then
    notify "You have no " & goodName(g) & " to sell"
    return
  end if
  set price to s.prices[g]
  set answer to ask "Sell how many of your " & plural(held, "crate") & " of " & goodName(g)
    & " at " & money(price) & " each? Each crate you sell pushes the price down 1%; all "
    & held & " would fetch " & money(saleTake(price, held)) & ". (a number, or max)"
  set n to crates(answer, held)
  if n is empty then
    return
  end if
  if n > held then
    notify "You only have " & plural(held, "crate") & " of " & goodName(g)
    return
  end if
  set cost to round(s.paid[g] * n / held)
  set s.paid[g] to s.paid[g] - cost
  set s.cargo[g] to held - n
  set take to saleTake(price, n)
  set s.cash to s.cash + take
  set s.prices[g] to afterSale(price, n)
  set profit to take - cost
  if profit >= 0 then
    set verdict to "a profit of " & money(profit)
  else
    set verdict to "a loss of " & money(-profit)
  end if
  set s.news to [
    "You sell " & plural(n, "crate") & " of " & goodName(g) & " for "
    & money(take) & ", " & verdict & ". The price here falls to " & money(s.prices[g]) & ".",
  ]
  checkStranded(s)
  store(s)
end sell

-- crates reads a number of crates from an answer: "max" or "all" means
-- most. It returns empty, having said why, when there is nothing to do.
function crates answer, most
  set a to text.lower(text.trim(answer))
  if a is empty then
    return empty
  end if
  if a is "max" or a is "all" then
    return most
  end if
  try
    set n to number(a)
  catch err
    notify "Please give a number of crates, like 5, or max"
    return empty
  end try
  if n < 1 or round(n) is not n then
    notify "Please give a whole number of crates, at least 1"
    return empty
  end if
  return n
end crates

-- ---------------------------------------------------------------------------
-- The shipyard

function repairCost s
  return (100 - s.hull) * 6
end repairCost

function repair
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "The shipwrights only work on a docked ship"
    return
  end if
  if s.hull >= 100 then
    notify "The hull is already sound"
    return
  end if
  set points to atMost(100 - s.hull, round((s.cash - s.cash mod 6) / 6))
  if points < 1 then
    notify "You cannot afford any repairs"
    return
  end if
  set s.hull to s.hull + points
  set s.cash to s.cash - points * 6
  set s.news to [
    "The shipwrights patch " & points & " points of hull for " & money(points * 6)
    & ". The hull is at " & s.hull & "%.",
  ]
  checkStranded(s)
  store(s)
end repair

function expandCost s
  return 1500 * (s.expansions + 1)
end expandCost

function expandHold
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "The shipwrights only work on a docked ship"
    return
  end if
  if s.expansions >= 3 then
    notify "The Wren cannot carry any more"
    return
  end if
  set cost to expandCost(s)
  if s.cash < cost then
    notify "A bigger hold costs " & money(cost)
    return
  end if
  set s.cash to s.cash - cost
  set s.hold to s.hold + 10
  set s.expansions to s.expansions + 1
  set s.news to [
    "The shipwrights rig ten more crate berths for " & money(cost) & ". The hold takes "
    & s.hold & " crates now.",
  ]
  store(s)
end expandHold

-- ---------------------------------------------------------------------------
-- Voyages

-- gasCost is the lift gas for a voyage: heavier ships burn more.
function gasCost s, days
  return days * (20 + cargoCount(s))
end gasCost

function setSail dest
  set s to load()
  if s is empty or s.phase is not "docked" then
    notify "The Wren is not at anchor"
    return
  end if
  set days to sailDays(s.port, dest)
  if days is 0 then
    notify "You are already at " & portName(dest)
    return
  end if
  if s.day + days > seasonLength() then
    notify "The season ends before you could reach " & portName(dest)
    return
  end if
  set cost to gasCost(s, days)
  if s.cash < cost then
    notify "The lift gas to " & portName(dest) & " costs " & money(cost)
      & ". Sell some cargo first."
    return
  end if
  set s.cash to s.cash - cost
  set s.dest to dest
  set s.daysLeft to days
  set s.phase to "sailing"
  set s.news to [
    "You cast off from " & portName(s.port) & " for " & portName(dest) & ", burning "
    & money(cost) & " of lift gas.",
  ]
  voyage(s)
  store(s)
end setSail

-- voyage sails the remaining days, one event a day, until the ship arrives,
-- meets raiders, or is wrecked.
function voyage s
  repeat while s.daysLeft > 0
    set s.day to s.day + 1
    set s.daysLeft to s.daysLeft - 1
    append(s.news, "Day " & s.day & ": " & voyageDay(s))
    if s.hull <= 0 then
      set s.hull to 0
      finish(s, "wrecked")
      return
    end if
    if s.phase is "encounter" then
      return
    end if
  end repeat
  arrive(s)
end voyage

function voyageDay s
  set roll to random.number(1, 100)
  if roll <= 18 then
    set damage to random.number(8, 20)
    set s.hull to s.hull - damage
    set said to "a squall batters the envelope (hull -" & damage & "%)."
    if cargoCount(s) > 0 and random.chance(0.35) then
      set said to said & " " & lose(s, random.number(1, 3)) & " lost overboard."
    end if
    return said
  else if roll <= 32 then
    set s.toll to atLeast(round((s.cash + cargoValue(s)) * 0.15), 40)
    set s.phase to "encounter"
    return "sky raiders close in, flying black kites! They demand " & money(s.toll)
      & " to let you pass. Pay them, or fight?"
  else if roll <= 38 then
    set room to s.hold - cargoCount(s)
    set g to random.pick(goods())
    set n to atMost(random.number(1, 4), room)
    if n < 1 then
      return "you pass drifting salvage, but the hold is too full to take it."
    end if
    set s.cargo[g] to s.cargo[g] + n
    return "you haul aboard drifting salvage: " & plural(n, "crate") & " of " & goodName(g) & "."
  end if
  return random.pick(
    [
      "fair winds and a clear sky.",
      "a long day above the clouds.",
      "the crew sings shanties as the islands slide by.",
      "a pod of sky whales keeps you company.",
      "fog, but the compass holds true.",
    ],
  )
end voyageDay

-- lose takes up to n crates of one held good off the ship and says which.
function lose s, n
  set held to []
  repeat for each g in goods()
    if s.cargo[g] > 0 then
      append(held, g)
    end if
  end repeat
  set g to random.pick(held)
  set gone to atMost(n, s.cargo[g])
  set s.paid[g] to s.paid[g] - round(s.paid[g] * gone / s.cargo[g])
  set s.cargo[g] to s.cargo[g] - gone
  return plural(gone, "crate") & " of " & goodName(g)
end lose

function arrive s
  set s.port to s.dest
  set s.dest to ""
  set s.phase to "docked"
  set s.prices to marketPrices(s)
  append(s.news, "You moor at " & portName(s.port) & ".")
  append(s.news, rumour(s))
  if s.day >= seasonLength() then
    append(s.news, "It is the last day of the season: sell what you can, then close the books.")
  end if
  checkStranded(s)
end arrive

function payToll
  set s to load()
  if s is empty or s.phase is not "encounter" then
    notify "There is nobody to pay"
    return
  end if
  set paid to atMost(s.toll, s.cash)
  set s.cash to s.cash - paid
  set s.phase to "sailing"
  set s.news to ["You hand over " & money(paid) & "."]
  -- What the purse cannot cover, the raiders take in cargo.
  set owed to s.toll - paid
  set taken to []
  repeat for each g in goods()
    repeat while owed > 0 and s.cargo[g] > 0
      set unit to round(s.paid[g] / s.cargo[g])
      set s.paid[g] to s.paid[g] - unit
      set s.cargo[g] to s.cargo[g] - 1
      set owed to owed - atLeast(unit, 1)
      append(taken, goodName(g))
    end repeat
  end repeat
  if taken is not empty then
    append(
      s.news,
      "The purse falls short, so they help themselves to " & plural(taken.length, "crate")
      & " of cargo.",
    )
  end if
  append(s.news, "The raiders wave you on.")
  voyage(s)
  store(s)
end payToll

function fight
  set s to load()
  if s is empty or s.phase is not "encounter" then
    notify "There is nobody to fight"
    return
  end if
  set s.phase to "sailing"
  -- A sound hull gives the crew heart.
  if random.chance(0.15 + s.hull / 250) then
    set loot to random.number(100, 450)
    set s.cash to s.cash + loot
    set s.news to [
      "Your crew drives the raiders off and seizes " & money(loot)
      & " from their kites!",
    ]
  else
    set damage to random.number(20, 35)
    set s.hull to s.hull - damage
    set s.news to ["The raiders rake the Wren (hull -" & damage & "%)."]
    if cargoCount(s) > 0 then
      append(s.news, "They make off with " & lose(s, random.number(3, 8)) & ".")
    end if
    if s.hull <= 0 then
      set s.hull to 0
      finish(s, "wrecked")
      store(s)
      return
    end if
  end if
  voyage(s)
  store(s)
end fight

-- checkStranded ends the game when a docked captain has no cargo and too
-- little money to sail anywhere or to buy anything to sell.
function checkStranded s
  if s.phase is not "docked" or cargoCount(s) > 0 then
    return
  end if
  if s.day >= seasonLength() or s.cash >= 20 then
    return
  end if
  finish(s, "stranded")
end checkStranded

-- ---------------------------------------------------------------------------
-- Drawing the bridge

function goodLine s, g
  set line to goodName(g) & ": " & money(s.prices[g]) & " a crate"
  set held to s.cargo[g]
  if held > 0 then
    set line to line & " · you hold " & held & " (paid " & money(round(s.paid[g] / held)) & " each)"
  end if
  return line
end goodLine

function sailLabel s, p
  if p is s.port then
    return portName(p) & " (moored here)"
  end if
  set days to sailDays(s.port, p)
  return "Sail to " & portName(p) & " · " & plural(days, "day") & " · " & money(gasCost(s, days))
end sailLabel

function canSail s, p
  if s.phase is not "docked" or p is s.port then
    return false
  end if
  set days to sailDays(s.port, p)
  return s.day + days <= seasonLength() and s.cash >= gasCost(s, days)
end canSail

function show s
  set table "ledger" to query "captain" order by score desc limit 10
  if s is empty then
    set text "status" to "Ballast & Bounty. You captain the cargo airship Wren for one "
      & seasonLength() & "-day season among five floating islands. Press New game to take command."
    set text "news" to "Buy cargo where it is cheap, sail it to where it is dear, and finish with "
      & money(charterTarget()) & " to earn a Guild charter. Mind the squalls and the sky raiders."
    hideMarket()
    return
  end if

  set place to "docked at " & portName(s.port)
  if s.phase is "encounter" then
    set place to "held up by raiders on the way to " & portName(s.dest)
  else if s.outcome is "wrecked" then
    set place to "wrecked on the way to " & portName(s.dest)
  else if s.phase is "over" then
    set place to "season over at " & portName(s.port)
  end if
  set text "status" to "Captain " & s.captain & " · Day " & s.day & " of " & seasonLength() & " · "
    & place & " · Purse " & money(s.cash) & " · Hull " & s.hull & "% · Hold "
    & cargoCount(s) & "/" & s.hold & " · Goal " & money(charterTarget())
  set text "news" to text.join(s.news, " ")

  set docked to s.phase is "docked"
  set text "tea-info" to goodLine(s, "tea")
  set text "copper-info" to goodLine(s, "copper")
  set text "orchids-info" to goodLine(s, "orchids")
  set text "clockwork-info" to goodLine(s, "clockwork")
  set text "salt-info" to goodLine(s, "salt")
  set button "buy-tea".enabled to docked
  set button "buy-copper".enabled to docked
  set button "buy-orchids".enabled to docked
  set button "buy-clockwork".enabled to docked
  set button "buy-salt".enabled to docked
  set button "sell-tea".enabled to docked and s.cargo.tea > 0
  set button "sell-copper".enabled to docked and s.cargo.copper > 0
  set button "sell-orchids".enabled to docked and s.cargo.orchids > 0
  set button "sell-clockwork".enabled to docked and s.cargo.clockwork > 0
  set button "sell-salt".enabled to docked and s.cargo.salt > 0

  set button "sail-halcyon".label to sailLabel(s, "halcyon")
  set button "sail-cinderreach".label to sailLabel(s, "cinderreach")
  set button "sail-ironspire".label to sailLabel(s, "ironspire")
  set button "sail-gullhaven".label to sailLabel(s, "gullhaven")
  set button "sail-mistfall".label to sailLabel(s, "mistfall")
  set button "sail-halcyon".enabled to canSail(s, "halcyon")
  set button "sail-cinderreach".enabled to canSail(s, "cinderreach")
  set button "sail-ironspire".enabled to canSail(s, "ironspire")
  set button "sail-gullhaven".enabled to canSail(s, "gullhaven")
  set button "sail-mistfall".enabled to canSail(s, "mistfall")

  set button "repair".label to "Repair the hull (" & money(repairCost(s)) & ")"
  set button "repair".enabled to docked and s.hull < 100 and s.cash >= 6
  if s.expansions >= 3 then
    set button "expand-hold".label to "The hold is as big as it gets"
    set button "expand-hold".enabled to false
  else
    set button "expand-hold".label to "Expand the hold +10 (" & money(expandCost(s)) & ")"
    set button "expand-hold".enabled to docked and s.cash >= expandCost(s)
  end if
  if s.day >= seasonLength() then
    set button "retire".label to "Close the books"
  else
    set button "retire".label to "Retire early and close the books"
  end if
  set button "retire".enabled to docked

  set button "pay-toll".label to "Pay the raiders " & money(atMost(s.toll, s.cash))
  set button "pay-toll".visible to s.phase is "encounter"
  set button "fight".visible to s.phase is "encounter"
  set button "new-game".enabled to s.phase is not "encounter"
end show

function hideMarket
  set text "tea-info" to "Cloud tea"
  set text "copper-info" to "Copper coil"
  set text "orchids-info" to "Glass orchids"
  set text "clockwork-info" to "Clockwork larks"
  set text "salt-info" to "Storm salt"
  set button "buy-tea".enabled to false
  set button "buy-copper".enabled to false
  set button "buy-orchids".enabled to false
  set button "buy-clockwork".enabled to false
  set button "buy-salt".enabled to false
  set button "sell-tea".enabled to false
  set button "sell-copper".enabled to false
  set button "sell-orchids".enabled to false
  set button "sell-clockwork".enabled to false
  set button "sell-salt".enabled to false
  set button "sail-halcyon".enabled to false
  set button "sail-cinderreach".enabled to false
  set button "sail-ironspire".enabled to false
  set button "sail-gullhaven".enabled to false
  set button "sail-mistfall".enabled to false
  set button "repair".enabled to false
  set button "expand-hold".enabled to false
  set button "retire".enabled to false
  set button "pay-toll".visible to false
  set button "fight".visible to false
end hideMarket
