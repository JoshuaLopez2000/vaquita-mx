import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_bloc/flutter_bloc.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:vaquita_mx/l10n/app_localizations.dart';
import 'package:vaquita_mx/src/api_client.dart';
import 'package:vaquita_mx/src/app.dart';
import 'package:vaquita_mx/src/features/app/application/app_cubit.dart';
import 'package:vaquita_mx/src/group_detail_screen.dart';
import 'package:vaquita_mx/src/models.dart';
import 'package:vaquita_mx/src/sheets.dart';
import 'package:vaquita_mx/src/store.dart';

class _MemorySessionStorage implements SessionStorage {
  final Map<String, String> _values = {};

  @override
  Future<void> delete(String key) async => _values.remove(key);

  @override
  Future<String?> read(String key) async => _values[key];

  @override
  Future<void> write(String key, String value) async => _values[key] = value;
}

Future<ApiClient> _authenticatedClient(
  Future<http.Response> Function(http.Request) handler,
) async {
  final storage = _MemorySessionStorage();
  await storage.write('session_token', 'test-access-token');
  await storage.write('refresh_token', 'test-refresh-token');
  await storage.write(
    'session_user',
    jsonEncode({
      'id': 'user_1',
      'name': 'Joshua',
      'email': 'joshua@example.com',
      'phone': '+525511112222',
      'salary_cents': 0,
    }),
  );
  final api = ApiClient(
    baseUrl: 'http://example.test',
    client: MockClient(handler),
    storage: storage,
  );
  await api.restoreSession();
  return api;
}

void main() {
  testWidgets('requires sign-in before opening the AI expense assistant',
      (tester) async {
    final store = DemoStore.seeded();
    await tester.pumpWidget(VaquitaApp(store: store));

    await tester.tap(find.byKey(const Key('group-cdmx-weekend')));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('ai-expense-assistant-button')));
    await tester.pumpAndSettle();

    expect(
      find.text(
        'Inicia sesión para analizar gastos o tickets con IA. El registro manual sigue disponible.',
      ),
      findsOneWidget,
    );
    expect(find.byKey(const Key('assistant-text-field')), findsNothing);
    store.dispose();
  });

  testWidgets('surfaces explicit offline notice when device has no internet',
      (tester) async {
    final api = await _authenticatedClient(
      (_) async => http.Response('{}', 200),
    );
    final store = DemoStore.offline(api, null);
    store.setConnectivityOnline(false);
    store.groups.add(
      ExpenseGroup(
        id: 'local_trip',
        name: 'Viaje Oaxaca',
        emoji: '🌮',
        members: const [
          Member(id: 'local_me', userId: 'user_1', role: 'owner', name: 'Joshua'),
          Member(id: 'local_luis', name: 'Luis'),
        ],
      ),
    );
    await tester.pumpWidget(VaquitaApp(store: store));

    await tester.tap(find.byKey(const Key('group-local_trip')));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('ai-expense-assistant-button')));
    await tester.pumpAndSettle();

    expect(
      find.text(
        'El asistente con IA requiere conexión a internet. Puedes agregar el gasto manualmente sin conexión.',
      ),
      findsOneWidget,
    );
    store.dispose();
  });

  testWidgets(
      'parses free-text tacos prompt, displays ambiguity banner, and mutates only after UI confirmation',
      (tester) async {
    var parseCalls = 0;
    var addExpenseCalls = 0;
    Map<String, dynamic>? postedExpense;

    final groupJson = {
      'id': 'grp_tacos',
      'name': 'Cena Viernes',
      'emoji': '🌮',
      'visibility': 'shared',
      'salary_split_enabled': false,
      'salary_split_available': false,
      'members': [
        {
          'id': 'user_1',
          'user_id': 'user_1',
          'role': 'owner',
          'name': 'Joshua',
          'active': true,
          'accepted': true,
        },
        {
          'id': 'mem_ana',
          'role': 'member',
          'name': 'Ana',
          'active': true,
          'accepted': true,
        },
        {
          'id': 'mem_beto',
          'role': 'member',
          'name': 'Beto',
          'active': true,
          'accepted': true,
        },
        {
          'id': 'mem_luis',
          'role': 'member',
          'name': 'Luis',
          'active': true,
          'accepted': true,
        },
      ],
      'expenses': <Map<String, dynamic>>[],
      'settlements': <Map<String, dynamic>>[],
      'balances': <String, int>{},
      'payment_relations': <Map<String, dynamic>>[],
    };

    final api = await _authenticatedClient((request) async {
      if (request.url.path == '/api/v1/assistant/expenses/parse') {
        parseCalls++;
        final body = jsonDecode(request.body) as Map<String, dynamic>;
        expect(body['group_id'], 'grp_tacos');
        expect(body.containsKey('members'), isFalse);
        return http.Response(
          jsonEncode({
            'provider': 'gemini',
            'confidence': 'medium',
            'expense_draft': {
              'description': 'Tacos',
              'amount_cents': 45000,
              'payer_id': 'user_1',
              'payers': [
                {'member_id': 'user_1', 'amount_cents': 45000},
              ],
              'participant_ids': ['user_1', 'mem_ana', 'mem_beto'],
              'split_mode': 'equal',
              'shares': <Map<String, dynamic>>[],
              'split_overpayment': true,
            },
            'preview_shares_cents': {
              'user_1': 15000,
              'mem_ana': 15000,
              'mem_beto': 15000,
            },
            'ambiguities': [
              {
                'code': 'excluded_member_interpretation',
                'message':
                    'Se excluyó a Luis del reparto (3 participante(s)). Si sí consumió y aún debe su parte, actívalo antes de guardar.',
              },
            ],
            'unmatched_names': <String>[],
          }),
          200,
          headers: {'content-type': 'application/json; charset=utf-8'},
        );
      }
      if (request.url.path == '/api/v1/groups/grp_tacos/expenses' &&
          request.method == 'POST') {
        addExpenseCalls++;
        postedExpense = jsonDecode(request.body) as Map<String, dynamic>;
        return http.Response(jsonEncode(groupJson), 201);
      }
      if (request.url.path == '/api/v1/groups') {
        return http.Response(
          jsonEncode({
            'groups': [groupJson],
          }),
          200,
        );
      }
      if (request.url.path == '/api/v1/status') {
        return http.Response(jsonEncode({'contacts': <dynamic>[]}), 200);
      }
      return http.Response('{}', 200);
    });

    final store = DemoStore.offline(api, null);
    store.groups.add(ExpenseGroup.fromJson(groupJson));

    await tester.pumpWidget(VaquitaApp(store: store));
    await tester.tap(find.byKey(const Key('group-grp_tacos')));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('ai-expense-assistant-button')));
    await tester.pumpAndSettle();

    await tester.enterText(
      find.byKey(const Key('assistant-text-field')),
      r'Ayer gasté $450 en tacos entre 4 personas, pero Luis no paga',
    );
    await tester.tap(find.byKey(const Key('assistant-analyze-button')));
    await tester.pumpAndSettle();

    // Draft parsed, but NO mutation has been executed before user confirmation!
    expect(parseCalls, 1);
    expect(addExpenseCalls, 0);

    expect(find.byKey(const Key('assistant-review-banner')), findsOneWidget);
    expect(
      find.byKey(
        const Key('assistant-ambiguity-excluded_member_interpretation'),
      ),
      findsOneWidget,
    );
    expect(
      find.byKey(const Key('expense-equal-preview-user_1')),
      findsOneWidget,
    );
    expect(find.text(r'$150.00'), findsNWidgets(3));

    final luisTile = tester.widget<CheckboxListTile>(
      find.byKey(const Key('expense-participant-checkbox-mem_luis')),
    );
    expect(luisTile.value, isFalse);

    await tester.ensureVisible(find.byKey(const Key('add-expense-submit')));
    await tester.tap(find.byKey(const Key('add-expense-submit')));
    await tester.pumpAndSettle();

    expect(addExpenseCalls, 1);
    expect(postedExpense?['description'], 'Tacos');
    expect(postedExpense?['amount_cents'], 45000);
    expect(
      postedExpense?['participant_ids'],
      equals(['user_1', 'mem_ana', 'mem_beto']),
    );
    store.dispose();
  });

  testWidgets(
      'supports receipt attachment on local groups without uploading group history and shows settlement receipt error',
      (tester) async {
    Map<String, dynamic>? parsePayload;
    var remoteExpenseCalled = false;
    var shouldFailAsSettlement = true;

    final api = await _authenticatedClient((request) async {
      if (request.url.path == '/api/v1/assistant/expenses/parse') {
        parsePayload = jsonDecode(request.body) as Map<String, dynamic>;
        if (shouldFailAsSettlement) {
          return http.Response(
            jsonEncode({
              'version': '1',
              'code': 'unsupported_settlement_receipt',
              'message': 'settlement receipt',
              'error': 'settlement receipt',
            }),
            422,
          );
        }
        return http.Response(
          jsonEncode({
            'provider': 'simulated',
            'confidence': 'high',
            'expense_draft': {
              'description': 'Taquería Local',
              'amount_cents': 36000,
              'payer_id': 'local_me',
              'payers': [
                {'member_id': 'local_me', 'amount_cents': 36000},
              ],
              'participant_ids': ['local_me', 'local_ana'],
              'split_mode': 'equal',
              'shares': <Map<String, dynamic>>[],
              'split_overpayment': true,
            },
            'preview_shares_cents': {
              'local_me': 18000,
              'local_ana': 18000,
            },
            'ambiguities': <Map<String, dynamic>>[],
            'unmatched_names': <String>[],
          }),
          200,
        );
      }
      if (request.url.path.contains('/expenses')) {
        remoteExpenseCalled = true;
      }
      return http.Response('{}', 200);
    });

    final store = DemoStore.offline(api, null);
    final localGroup = ExpenseGroup(
      id: 'local_group_99',
      name: 'Comida Local',
      emoji: '🥗',
      members: const [
        Member(id: 'local_me', userId: 'user_1', role: 'owner', name: 'Joshua'),
        Member(id: 'local_ana', name: 'Ana'),
      ],
    );
    store.groups.add(localGroup);
    final cubit = AppCubit(store);

    await tester.pumpWidget(
      BlocProvider.value(
        value: cubit,
        child: MaterialApp(
          locale: const Locale('es'),
          localizationsDelegates: AppLocalizations.localizationsDelegates,
          supportedLocales: AppLocalizations.supportedLocales,
          home: GroupDetailScreen(
            store: store,
            groupId: 'local_group_99',
            pickReceiptImage: (_) async => PickedReceiptImage(
              bytes: Uint8List.fromList([0x89, 0x50, 0x4E, 0x47]),
              mimeType: 'image/png',
              name: 'ticket_taqueria.png',
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('ai-expense-assistant-button')));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('assistant-pick-gallery')));
    await tester.pumpAndSettle();
    expect(
      find.byKey(const Key('assistant-attached-receipt')),
      findsOneWidget,
    );
    expect(find.text('ticket_taqueria.png'), findsOneWidget);

    // First attempt returns unsupported_settlement_receipt error inline.
    await tester.tap(find.byKey(const Key('assistant-analyze-button')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('assistant-error-banner')), findsOneWidget);

    // Second attempt succeeds with simulated badge and saves locally on confirm.
    shouldFailAsSettlement = false;
    await tester.tap(find.byKey(const Key('assistant-analyze-button')));
    await tester.pumpAndSettle();

    expect(parsePayload?['members'], isNotNull);
    expect(parsePayload?['image_mime_type'], 'image/png');
    expect(find.byKey(const Key('assistant-simulated-badge')), findsOneWidget);

    await tester.ensureVisible(find.byKey(const Key('add-expense-submit')));
    await tester.tap(find.byKey(const Key('add-expense-submit')));
    await tester.pumpAndSettle();

    expect(remoteExpenseCalled, isFalse);
    expect(localGroup.expenses.length, 1);
    expect(localGroup.expenses.first.description, 'Taquería Local');
    expect(localGroup.expenses.first.amountCents, 36000);

    await cubit.close();
    store.dispose();
  });
}
